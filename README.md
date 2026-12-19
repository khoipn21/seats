# Seats

Create an event, share one link, and let guests reserve a seat or join the waitlist. No accounts required.

[Open the shared demo](https://seats.khoipn.com/e/demo) or run this from the repository root with Docker Compose:

```sh
docker compose up --build -d --wait
```

Open [localhost:8080](http://localhost:8080) and choose **View demo**. On first start, give the app a moment to initialize its database. A fresh database starts with five guests and one open seat. The sample is seeded only once; if it's full or past its start time, create a fresh event. Stop with `docker compose down` to keep your data.

## Try the last seat

1. In browser A, create a future event with capacity **1**. Reserve the seat, then choose **Copy link**.
2. Open the link in browser B (a separate profile works too). Use a different email to join. You should see **Waitlist #1**.
3. In A, choose **Cancel reservation** and confirm. Refresh B: it now says **Seat confirmed**. Rejoin in A to see the queue start again.

Two ordinary tabs share an HttpOnly cookie. **Sign up another guest** lets one browser manage several registrations, but anyone using that profile can cancel any of them. Clearing the cookie loses that access, and another device can't recover it by entering the email.

## Rules and tradeoffs

- Anyone with the link can see display names on both lists. Use fictional details on the shared demo. Email addresses never appear on the roster.
- One active signup per trimmed, lowercased email per event. Seats stores an event-specific digest instead of the address. It detects duplicates but doesn't verify identity. Someone with the database could still check guesses against a digest.
- Capacity is fixed at 1–1,000. The organizer enters local time; PostgreSQL stores an instant and guests see it in their own time zone. The server closes signup and cancellation at the start.
- The [Go service](internal/seats/store.go) locks the event row before assigning a place. Database acceptance order, not click time, determines who gets the last seat. The first guests up to capacity are confirmed; everyone else waits in order. Canceling a confirmed seat promotes the first person waiting. Leaving the waitlist only renumbers the queue. Rejoining puts you last.

One ordered roster avoids keeping two lists in sync or running a promotion job. The trade-off is that writes to a popular event wait their turn and each response includes the full roster. That's reasonable for small events. Go serves the [React and TypeScript client](web/src/main.tsx) and the API on one origin, so only the app and PostgreSQL need to run.

There are no live updates or emails. Refresh to see other guests' changes. Before wider use, the next priorities would be abuse limits and a verified way to recover a booking. Email notifications would require a new decision about retaining contact details.

## Checks

The [integration tests](internal/seats/integration_test.go) race two real PostgreSQL connections for one seat. They check both signup responses as well as the final roster: a correct headcount alone wouldn't catch two people being told they were confirmed. They also check promotion, duplicate emails, stale cancellations after rejoining, ownership and the start cutoff.

With Go 1.26, export `TEST_DATABASE_URL` pointing to your own scratch PostgreSQL database with permission to `CREATE SCHEMA`. The tests skip if it's unset.

```sh
go test -race ./...
```

For the [browser test](web/test/booking.test.mjs), keep the local app running and use Node 22.22+ and Chrome. Two guests see the same available seat before either submits. The second guest must see their actual waitlist position, then be able to cancel after promotion.

```sh
npm --prefix web ci && npm --prefix web test
```

## Deployment

The [CI workflow](.github/workflows/ci.yml) checks pull requests and pushes to `main`. Only a verified push to `main` can deploy through the `production` environment.

- Scope `DEPLOY_HOST`, `DEPLOY_KEY` and `DEPLOY_KNOWN_HOSTS` to that environment. Pin the SSH host key. The `seats-deploy` account can only invoke the [host release script](deploy/release.sh) via a forced command, with no shell or Docker access. The script checks the requested commit against the public `main` branch before building and again before switching.
- Keep the [production Compose configuration](deploy/compose.yaml) and [role setup](deploy/create-role.sql) in `/opt/seats` on the host. Its host-only `.env` needs separate random hex values for `POSTGRES_PASSWORD` and `SEATS_PASSWORD`. Never reuse the local defaults. Cloudflare Tunnel routes HTTPS to `127.0.0.1:8234`. PostgreSQL has no published port.
- Check [health and revision](https://seats.khoipn.com/healthz) against the deployed commit. For a failed switch, inspect `/opt/seats/release.log`. The script restores the previous healthy image if available. This doesn't roll back database changes. Never use `docker compose down -v` for rollback: it removes the data volume.

## Time and AI-assisted review

About an hour total, including roughly ten minutes of earlier research and the AI-assisted build, review and testing. Three checks changed the initial AI-generated design:

- **Database access.** The first draft reused `POSTGRES_USER=seats` as the app login, making it a superuser in the official image. After separating the app role in the init SQL, `pg_roles` showed superuser, create-database and create-role privileges all disabled.
- **Copy link.** Playwright timed out looking for the visible label. The accessibility tree showed a nameless button because the label used `role="status"`. Moving `aria-live` to the [wrapper](web/src/main.tsx) fixed the lookup. Browser checks verified the copied URL and the manual fallback.
- **Two fresh tabs.** In Chrome, delaying the first event response until a second tab joined let the late cookie overwrite the signup cookie. After reload, cancellation was gone. [Web Locks](web/src/api.ts) now serialize initial reads where supported, and only a successful event read establishes the cookie. Repeating the check produced one initial cookie and preserved cancellation after reload.
