package seats

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"
)

func (s *server) createInvitation(w http.ResponseWriter, r *http.Request, ownerID int64) {
	var input struct {
		Label string `json:"label"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	label := strings.TrimSpace(input.Label)
	if !validText(label, 60) {
		problem(w, http.StatusBadRequest, "Enter an invitation label of 1–60 characters.")
		return
	}
	var result struct {
		ID        string    `json:"id"`
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expiresAt"`
	}
	result.Token = accountToken()
	err := s.db.QueryRow(r.Context(), `INSERT INTO invitations (label, token_hash)
		VALUES ($1, $2) RETURNING id::text, expires_at`,
		label, ownerHash(result.Token)).Scan(&result.ID, &result.ExpiresAt)
	if err != nil {
		storeError(w, err)
		return
	}
	s.updates.organizerChanged(ownerID)
	writeJSON(w, http.StatusCreated, result)
}

func (s *server) listInvitations(w http.ResponseWriter, r *http.Request, _ int64) {
	type invitation struct {
		ID        string    `json:"id"`
		Label     string    `json:"label"`
		ExpiresAt time.Time `json:"expiresAt"`
		Username  string    `json:"username"`
		Status    string    `json:"status"`
	}
	rows, err := s.db.Query(r.Context(), `
		SELECT i.id::text, i.label, i.expires_at, coalesce(o.username, ''),
			CASE WHEN i.revoked_at IS NOT NULL OR o.revoked_at IS NOT NULL THEN 'revoked'
			     WHEN i.organizer_id IS NOT NULL THEN 'active'
			     WHEN i.expires_at <= statement_timestamp() THEN 'expired'
			     ELSE 'pending' END
		FROM invitations i LEFT JOIN organizers o ON o.id = i.organizer_id
		ORDER BY i.id DESC`)
	if err != nil {
		storeError(w, err)
		return
	}
	items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[invitation])
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string][]invitation{"invitations": items})
}

var errInvitationUnavailable = errors.New("This invitation is no longer available. Ask the site owner for a new link.")

func (s *server) redeemInvitation(w http.ResponseWriter, r *http.Request) {
	var input struct {
		credentials
		Token string `json:"token"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	if !tokenPattern.MatchString(input.Token) {
		problem(w, http.StatusBadRequest, "Enter a valid invitation token.")
		return
	}
	if !s.limiter.start(w, &input.credentials) {
		return
	}
	defer s.limiter.finish()

	// Reject unusable tokens before bcrypt without holding a pool connection
	// while hashing. The conditional UPDATE below is the actual one-time claim.
	ctx := r.Context()
	var id, ownerID int64
	err := s.db.QueryRow(ctx, `
		SELECT id, (SELECT id FROM organizers WHERE role = 'owner')
		FROM invitations WHERE token_hash = $1 AND organizer_id IS NULL
		AND revoked_at IS NULL AND expires_at > statement_timestamp()`,
		ownerHash(input.Token)).Scan(&id, &ownerID)
	if errors.Is(err, pgx.ErrNoRows) {
		problem(w, http.StatusConflict, errInvitationUnavailable.Error())
		return
	}
	if err != nil {
		storeError(w, err)
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(input.Password), bcrypt.DefaultCost)
	if err != nil {
		storeError(w, err)
		return
	}
	actor := organizer{Username: input.Username, Role: "organizer"}
	token := accountToken()
	err = writeTx(ctx, s.db, func(tx pgx.Tx) error {
		if err := actor.insert(ctx, tx, hash); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE invitations SET organizer_id = $2 WHERE id = $1
			AND organizer_id IS NULL AND revoked_at IS NULL AND expires_at > clock_timestamp()`,
			id, actor.ID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errInvitationUnavailable
		}
		return s.issueSession(r, tx, actor.ID, token)
	})
	switch err {
	case nil:
		s.updates.organizerChanged(ownerID)
		s.setSession(w, token)
		writeJSON(w, http.StatusCreated, actor)
	case errInvitationUnavailable, errUsernameTaken:
		problem(w, http.StatusConflict, err.Error())
	default:
		storeError(w, err)
	}
}

func (s *server) revokeInvitation(w http.ResponseWriter, r *http.Request, ownerID int64) {
	raw := r.PathValue("id")
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 || strconv.FormatInt(id, 10) != raw {
		problem(w, http.StatusNotFound, "Invitation not found.")
		return
	}
	ctx := r.Context()
	var organizerID int64
	err = writeTx(ctx, s.db, func(tx pgx.Tx) error {
		// Serialize with redemption. If it won, revoke the resulting account,
		// even when the original link's seven days have already elapsed.
		var canRevoke bool
		err := tx.QueryRow(ctx, `SELECT coalesce(organizer_id, 0),
			revoked_at IS NULL AND (organizer_id IS NOT NULL OR expires_at > clock_timestamp())
			FROM invitations WHERE id = $1 FOR UPDATE`, id).Scan(&organizerID, &canRevoke)
		if err != nil {
			return err
		}
		if !canRevoke {
			return errInvitationUnavailable
		}
		_, err = tx.Exec(ctx, `UPDATE invitations SET revoked_at = clock_timestamp() WHERE id = $1`, id)
		if err != nil || organizerID == 0 {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE organizers SET revoked_at = clock_timestamp()
			WHERE id = $1 AND role = 'organizer'`, organizerID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errInvitationUnavailable
		}
		_, err = tx.Exec(ctx, `DELETE FROM organizer_sessions WHERE organizer_id = $1`, organizerID)
		return err
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		problem(w, http.StatusNotFound, "Invitation not found.")
	case errors.Is(err, errInvitationUnavailable):
		problem(w, http.StatusConflict, "That invitation is already revoked or expired.")
	case err != nil:
		storeError(w, err)
	default:
		s.updates.organizerChanged(ownerID)
		if organizerID != 0 {
			s.updates.organizerChanged(organizerID)
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
