# Seats

Organizers share a signup link. Guests reserve a seat or join a numbered waitlist without an account. When someone cancels, the next guest sees their promotion on the open page.

[Open the shared demo](https://seats.khoipn.com/e/demo) or run this from the repository root with Docker Compose:

```sh
docker compose up --build -d --wait
```

Open [localhost:8080](http://localhost:8080). Allow a moment for the first database setup. A fresh installation has five guests and one open seat. The demo is seeded only once; a restart keeps changes. Stop with `docker compose down` to keep your data.

## Watch the last seat change hands

1. Open the same event in two different browser profiles. Try the shared demo with fictional details, or create a local event with capacity **1** for a repeatable run.
2. Reserve the last seat in A. In B, watch **Reserve a seat** change to **Join waitlist**. Join with a different email and look for **Waitlist #1**.
3. Cancel in A. Leave B open: its status changes to **Seat confirmed** without a reload. An organizer watching the roster sees the change too.

Two ordinary tabs share an HttpOnly cookie. **Sign up another guest** lets one browser manage several registrations, but anyone using that profile can cancel any of them. Clearing the cookie loses that access, and another device can't recover it by entering the email.

## Host an event

On the shared site, use a private invitation from the site owner. There’s no public organizer signup or default password. For a **local** installation, create its single site owner once from Bash. Choose a password of 12–72 bytes; this reads it without showing it or putting it in shell history.

```bash
IFS= read -rsp 'Local owner password: ' password; echo
printf '%s\n' "$password" | docker compose exec -T app /app/seats create-owner studio
unset password
```

Sign in as `studio` at [Organizer sign in](http://localhost:8080/organizer). The command won’t overwrite an owner. It assigns the seeded demo only; existing unowned events stay available by their original links.

- **My events → New event** creates an event you control. **Copy link** shares the guest page, never the management URL.
- Open an event to edit details, pause or reopen signups, or cancel the event permanently. Pausing still allows withdrawals and promotion. Cancellation keeps a read-only roster.
- **Invitations** is for the site owner. Create and copy a one-use link, then share it privately. It expires in seven days. Revoking access disables a pending link or signs the organizer out and prevents future sign-in. Each organizer, including the site owner, manages only their own events.

## Rules and tradeoffs

- Anyone with the link can see display names on both lists. Use fictional details on the shared demo. Email addresses never appear on the roster.
- One active signup per trimmed, lowercased email per event. Seats stores an event-specific digest instead of the address. It detects duplicates but doesn't verify identity. Someone with the database could still check guesses against a digest.
- Capacity is 1–1,000. An increase promotes guests in order. A decrease can’t displace anyone confirmed. Times are entered and shown locally, stored as instants, and enforced by the server. At the start, signups, withdrawals and organizer changes close.
- The [Go service](internal/seats/store.go) locks the event row before assigning a place. Database acceptance order, not click time, determines who gets the last seat. The first guests up to capacity are confirmed; everyone else waits in order. Canceling a confirmed seat promotes the first person waiting. Leaving the waitlist only renumbers the queue. Rejoining puts you last.

### Why live updates, not a booking queue?

A promotion is easy to miss if the next guest has to refresh. The [server-sent events stream](internal/seats/stream.go) sends a change signal **after commit**, not a shared copy of someone’s roster. Each open view fetches its own authorized data. The [client](web/src/live.ts) combines changes during an outstanding read and resynchronizes on reconnect. A roster revision prevents late reads from undoing a newer result. A separate settings version protects an organizer’s draft without rejecting an edit just because a guest joined.

One ordered roster avoids two lists or a promotion worker drifting out of sync. A broker would add another wait before a guest learns the result. The trade-off is that writes for a popular event serialize, and returning the full roster costs more as it grows. This app targets small events on one Go instance, serving the React client and API alongside PostgreSQL. Multiple instances would need shared change notifications, not a different source of truth for seats.

There are no email notifications, guest account recovery or public account registration. Before wider use, prioritize abuse controls for public requests and a verified recovery path. Sending email would require revisiting what contact data to retain.

## Checks

The [PostgreSQL integration tests](internal/seats/integration_test.go) check what competing guests are told, not just the final headcount: a correct count alone wouldn’t catch two confirmations. They also cover ownership, invitations, cancellation retries, FIFO order, capacity, and competing organizer and guest changes.

With Go 1.26, export `TEST_DATABASE_URL` pointing to your own scratch PostgreSQL database with permission to `CREATE SCHEMA`. The tests skip if it's unset.

```sh
go test -race ./...
```

The [Chrome test](web/test/booking.test.mjs) exercises an actual stale submission, live promotion, draft preservation and reconnect. Use a local test installation with Chrome, Node 22.22+ and a local organizer. It creates a test event. For the `studio` account above, run from the repository root in Bash:

```bash
npm --prefix web ci
IFS= read -rsp 'Local organizer password: ' password; echo
SEATS_E2E_USERNAME=studio SEATS_E2E_PASSWORD="$password" npm --prefix web test
unset password
```

## Deployment

The [CI workflow](.github/workflows/ci.yml) checks pull requests and pushes to `main`. Only a verified push to `main` can deploy through the `production` environment.

- Scope `DEPLOY_HOST`, `DEPLOY_KEY` and `DEPLOY_KNOWN_HOSTS` to that environment. Pin the SSH host key. The `seats-deploy` account can only invoke the [host release script](deploy/release.sh) via a forced command, with no shell or Docker access. The script checks the requested commit against the public `main` branch before building and again before switching.
- Keep the [production Compose configuration](deploy/compose.yaml) and [role setup](deploy/create-role.sql) in `/opt/seats` on the host. Its host-only `.env` needs separate random hex values for `POSTGRES_PASSWORD` and `SEATS_PASSWORD`. Never reuse the local defaults. Cloudflare Tunnel routes HTTPS to `127.0.0.1:8234`. PostgreSQL has no published port.
- Check [health and revision](https://seats.khoipn.com/healthz) against the deployed commit. For a failed switch, inspect `/opt/seats/release.log`. The script restores the previous healthy image if available. This doesn't roll back database changes. Never use `docker compose down -v` for rollback: it removes the data volume.

## Time and AI-assisted review

About two hours of active work, including research, the first release, and the live organizer workflow. Three checks changed the initial AI-generated design:

- **Database access.** The first draft reused `POSTGRES_USER=seats` as the app login, making it a superuser in the official image. After separating the app role in the init SQL, `pg_roles` showed superuser, create-database and create-role privileges all disabled.
- **Promotion without refresh.** The initial browser test reloaded the waiting guest’s page. It proved the database promoted the right person, but nobody watching the page would know. I replaced that flow with live updates and checked that promotion and recovery happen without navigation.
- **Two fresh tabs.** In Chrome, delaying the first event response until a second tab joined let the late cookie overwrite the signup cookie. After reload, cancellation was gone. [Web Locks](web/src/api.ts) now serialize initial reads where supported, and only a successful event read establishes the cookie. Repeating the check produced one initial cookie and preserved cancellation after reload.
