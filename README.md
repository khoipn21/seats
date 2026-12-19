# Seats

Browse upcoming events, reserve a seat or join a numbered waitlist without an account. When someone cancels, the next guest sees their promotion on the open page.

[Upcoming events](https://seats.khoipn.com/) · [Sunday Sketch Club](https://seats.khoipn.com/e/demo) · [Botanical Sun Prints](https://seats.khoipn.com/e/DOYOTCDRJZXMTSXGYGTF7TSRR2) · [Run locally](#run-locally) · [Source code](https://github.com/khoipn21/seats) · [Test results](#what-i-tested-and-why) · [AI usage](#ai-usage)

## Part 1: Written answers

**Pham Ngoc Khoi** · [GitHub](https://github.com/khoipn21) · [Portfolio](https://portfolio.khoipn.com/) · [Murmur chat app](https://github.com/khoipn21/murmur-chatapp) · [Sleepytoken data-loss fix](https://github.com/erkamyaman/sleepytoken/pull/91)

### 1. What did you do when the requirements were unclear?

In [Agav](https://github.com/prapaa-ai/agav/pull/1374), I took “cap the retry delay” to mean that if a provider asked us to wait an hour, we should wait two minutes and try again. A [reviewer pointed out](https://github.com/prapaa-ai/agav/pull/1374#discussion_r4927970102) that we'd be 58 minutes early. That example helped me separate two questions: how long should the user wait, and when is it safe to retry? I changed the rule to honor delays up to two minutes and return the original error immediately for anything longer, so the user can switch providers. I [tested the one-hour case](https://github.com/prapaa-ai/agav/pull/1374#discussion_r4934895487) by counting requests: exactly one, with no retry scheduled.

### 2. When was an AI suggestion risky, and how did you catch it?

An [AI reviewer on Notchfolk](https://github.com/galyarderlabs/notchfolk/pull/124#discussion_r4609813581) suggested setting `_owner = null` when a terminal helper failed an identity check. I traced what would happen the next time someone opened the terminal. The service name was still taken, even though we didn't trust the process holding it. Clearing the field would remove the guard that stopped us from launching another helper in that situation. I kept ownership and verified identity separate and [explained the failure case in review](https://github.com/galyarderlabs/notchfolk/pull/124#discussion_r4609865617).

### 3. What's the fastest you've shipped something real, and what did you defer?

The fastest deployment I can document is Seats: about 43 minutes from the [first commit](https://github.com/khoipn21/seats/commit/0b4d960dbc80f124a4f03699c65cebf118c3c600) to the [first live release](https://github.com/khoipn21/seats/actions/runs/50461748717). That's the release window, not total work time. I kept the test for two people claiming the last seat, but deferred organizer accounts and live updates. A guest could already get promoted automatically, though they had to refresh to find out. I [added both](https://github.com/khoipn21/seats/pull/9) after seeing how easy it was to miss a promotion and how little control a host had after sharing the link.

### 4. How do you keep quality high when AI generates code quickly?

Before accepting a change, I ask what could still be broken even if the proposed test passed. In [sq](https://github.com/neilotoole/sq/pull/1823), checking for a download error wasn't enough: several file detectors could each make the same failed request. I counted the requests instead and saw two before the fix, one after, and a successful retry on a later attempt. On [BioWeave](https://portfolio.khoipn.com/projects/bioweave), a team hackathon demo where I owned the 3D pipeline, I didn't let the agent that generated a model approve its own work. We checked the parts against their source data and reviewed the render separately.

## Part 2: Seats

**Time spent:** About two hours of active work on the original submission, including research, implementation, testing, deployment and the organizer workflow. I added rich descriptions and custom thumbnails after the assessment build.

### Run locally

From the repository root, with Docker Compose installed:

```sh
docker compose up --build -d --wait
```

Open [localhost:8080](http://localhost:8080) to browse published events in start-time order. Select **Register** or **Join waitlist** to open an event and enter your details. A fresh database starts with Sunday Sketch Club, five guests and one open seat. The seed runs once, so restarting keeps changes. Stop with `docker compose down` to keep the data.

### Watch the last seat change hands

1. Open the event in two different browser profiles. The public demo is shared, so use fictional details. For a repeatable test, [create a local event](#host-an-event) with capacity **1**.
2. In A, enter a name and email to reserve the last seat. In B, watch **Reserve a seat** change to **Join waitlist**. Join with a different email and look for **Waitlist #1**.
3. Cancel in A. Leave B open: its status changes to **Seat confirmed** without a reload. An organizer watching the roster sees the change too.

Two ordinary tabs share an HttpOnly cookie. **Sign up another guest** lets one browser manage several registrations, but anyone using that profile can cancel any of them. Clearing the cookie loses that access, and another device can't recover it by entering the email.

### Host an event

**Hosted review:** Sign in to the [organizer dashboard](https://seats.khoipn.com/organizer) as `studio_host` with the password shared separately. This organizer can manage its own events, including Botanical Sun Prints. It can't invite others or edit the original shared demo. Use fictional details: everyone with this login can see saved events.

**Local setup:** There’s no default password or public organizer signup. To test event creation without a private invitation, create the local site owner once from Bash. Choose a password of 12–72 bytes; this reads it without showing it or putting it in shell history.

```bash
IFS= read -rsp 'Local owner password: ' password; echo
printf '%s\n' "$password" | docker compose exec -T app /app/seats create-owner studio
unset password
```

Sign in as `studio` at [Organizer sign in](http://localhost:8080/organizer). The command won’t overwrite an owner. It assigns the seeded demo only; existing unowned events stay available by their original links.

- **My events → New event** asks for a title, a future date and time, and capacity. **Copy link** shares the guest page, where anyone with the link can see event details, seats left, confirmed guests and the numbered waitlist.
- **Publish on homepage** is checked for new events. Uncheck it to share an event by link only. The homepage shows published events until they start, including full events accepting waitlist entries. Pausing hides an event until you reopen signups. Canceling removes it from the list.
- Open an event to edit details, pause or reopen signups, or cancel the event permanently. Pausing still allows withdrawals and promotion. Cancellation keeps a read-only roster.
- **Invitations** is for the site owner. Create and copy a one-use link, then share it privately. It expires in seven days. Revoking access disables a pending link or signs the organizer out and prevents future sign-in. Each organizer, including the site owner, manages only their own events.

### Customize an event

In **New event** or **Edit details**, both of these fields are optional:

- **Event thumbnail:** Choose a JPEG, PNG or WebP up to 5 MiB, 20 megapixels and 8,192 pixels per side. Preview the square crop before saving, choose a different file to replace it, or use **Remove thumbnail** to restore the chair illustration. Put essential information in the description, not just in the picture.
- **Description:** Format up to 5,000 characters with bold, italic, underline, bullets or a numbered list. Clear the editor and save to remove the description.

The image and description publish with the rest of the event. Guests with the page open see saved changes without refreshing or losing a signup in progress.

### Assumptions

- Guests don't need an account. The homepage shows availability, not a roster. Anyone who opens an event can see display names, never email addresses. Unlisting removes the event from the homepage but does not revoke its link. Only the site owner and invited organizers can create events.
- One active signup per trimmed, lowercased email per event. Seats stores an event-specific digest instead of the address. It detects duplicates but doesn't verify identity. Someone with the database could still check guesses against a digest.
- Capacity is 1–1,000. An increase promotes guests in order. A decrease can’t displace anyone confirmed. Times are entered and shown locally, stored as instants, and enforced by the server. At the start, signups, withdrawals and organizer changes close.
- First come, first served means the order the database accepts signups, not browser click time. Leaving the waitlist renumbers it without changing anyone's seat. Rejoining puts you last.

### Key decisions and trade-offs

**One ordered roster.** The [Go service](internal/seats/store.go) locks the event row in PostgreSQL before assigning a place. The first guests up to capacity are confirmed; everyone else waits in order. When a confirmed guest leaves, the first person waiting moves inside that cutoff in the same transaction. There's no second list to synchronize or background job that might fail after a cancellation. Writes for a popular event have to wait their turn, but unrelated events don't share that lock.

**One extra feature: live promotion.** A guest waiting for a seat shouldn't have to keep refreshing. After a change commits, the [server-sent events stream](internal/seats/stream.go) tells open pages to fetch their own authorized view. It never broadcasts a guest's private booking state. The [client](web/src/live.ts) resynchronizes on reconnect and ignores older roster revisions. A separate settings version lets a host keep editing the title while guests sign up.

**Two services.** Go serves the React and TypeScript client and the API from one origin. That keeps a local run to the app and PostgreSQL. A message queue would delay the booking answer without resolving who gets the last seat.

**Event content.** The rich-text editor saves a structured document. The server accepts only supported formatting, and React renders the text without inserting arbitrary HTML. For thumbnails, Go checks the image before decoding, honors JPEG orientation and re-encodes a JPEG up to 1,440 pixels on the longest edge, without the original metadata. The upload finishes before the event transaction takes its lock. If an edit fails, the previous image stays attached. Only the currently attached image is served through the event link.

### Limitations and next steps

I'd start with rate limits on public signups and a verified way to recover a booking after losing the browser cookie. There are no email notifications; adding them would require deciding how long to retain contact details. For larger events, I'd paginate the roster rather than fetch it all on each change. Running multiple Go instances would also need shared change notifications, while PostgreSQL would still decide seat allocation.

### What I tested and why

The [PostgreSQL integration tests](internal/seats/integration_test.go) check what competing guests are told, not just the final headcount: a correct count alone wouldn’t catch two confirmations. They also cover ownership, invitations, cancellation retries, FIFO order, capacity, and competing organizer and guest changes. The [event content tests](internal/seats/content_test.go) cover malformed images, unsupported formatting, stale edits, removal and cross-organizer access.

In a separate local check, 64 simultaneous signups for 8 seats produced 8 confirmations and 56 waitlist entries. When 8 cancellations raced 8 new arrivals, the first 8 people already waiting got the seats. Of 16 concurrent submissions for the same email, only one succeeded.

To run the integration tests with Go 1.26, export `TEST_DATABASE_URL` pointing to your own scratch PostgreSQL database with permission to `CREATE SCHEMA`. The tests skip if it's unset.

```sh
go test -race ./...
```

The [Chrome tests](web/test/booking.test.mjs) check what guests actually see after a stale submission, promotion, reconnection or a live content edit, and whether a host loses an unsaved edit. Use a local test installation with Chrome, Node 22.22+ and a local organizer. The tests create event data. For the `studio` account above, run from the repository root in Bash:

```bash
npm --prefix web ci
IFS= read -rsp 'Local organizer password: ' password; echo
SEATS_E2E_USERNAME=studio SEATS_E2E_PASSWORD="$password" npm --prefix web test
unset password
```

### AI usage

I used AI coding agents to draft the UI, API, tests and documentation. Three places where I changed the proposed solution or its checks:

- **Database privileges.** The first draft used the database bootstrap user as the application login. That gave the web app superuser access it didn't need. I separated the roles and checked `pg_roles` on a fresh database: the app could neither act as a superuser nor create databases or roles.
- **A misleading browser test.** The generated test refreshed the waiting guest's page after cancellation, hiding the fact that the open page stayed stale. I asked for real-time updates and a test that left the page alone. The waiting browser now shows **Seat confirmed** without navigation, including after a connection interruption.
- **Lost cancellation access.** The first version assumed the browser would finish setting its cookie before a second tab opened. In Chrome, delaying the first response until the second tab had booked a seat let the late cookie overwrite the one needed to cancel. I changed [initial session setup](web/src/api.ts) to serialize the first reads with Web Locks where supported. Repeating the delayed-response test produced one initial cookie and preserved cancellation after reload.

### Thumbnail storage

**Local development and CI** store thumbnails in the existing PostgreSQL volume. No Cloudflare account is required. **Production** uses a private Cloudflare R2 bucket. The [Worker](deploy/thumbnails/worker.js) has access only to that bucket; its bearer token stays on the server. Guests and organizers never need Cloudflare credentials.

To deploy your own storage:

1. Sign in to your Cloudflare account with Wrangler and create a private bucket with `wrangler r2 bucket create seats-thumbnails`. If you choose a different name, update the [bucket binding](deploy/thumbnails/wrangler.jsonc).
2. Generate a random 32-byte token as 64 lowercase hexadecimal characters. Store it as `R2_WORKER_TOKEN` in a private file outside the repository, then run `wrangler deploy --config deploy/thumbnails/wrangler.jsonc --secrets-file /path/to/worker.env --no-bundle`. Keep the bucket's public access disabled.
3. Set `R2_WORKER_URL` to the deployed HTTPS origin and `R2_WORKER_TOKEN` to the same secret in the host-only environment. Deploy the app, save a thumbnail, then open its guest link in a separate browser. For local R2 testing, supply both variables to Compose using a separate test bucket and Worker.

Changing storage backends does not copy existing images. Replaced or unclaimed uploads are queued for deletion. If storage is unavailable, cleanup retries later. A detached image is no longer served through its event link even while cleanup is pending.

### Deployment

The [CI workflow](.github/workflows/ci.yml) checks pull requests and pushes to `main`. Only a verified push to `main` can deploy through the `production` environment.

- Scope `DEPLOY_HOST`, `DEPLOY_KEY` and `DEPLOY_KNOWN_HOSTS` to that environment. Pin the SSH host key. The `seats-deploy` account can only invoke the [host release script](deploy/release.sh) via a forced command, with no shell or Docker access. The script checks the requested commit against the public `main` branch before building and again before switching.
- Keep the [production Compose configuration](deploy/compose.yaml) and [role setup](deploy/create-role.sql) in `/opt/seats` on the host. Its host-only `.env` needs separate random hex values for `POSTGRES_PASSWORD` and `SEATS_PASSWORD`. Never reuse the local defaults. Cloudflare Tunnel routes HTTPS to `127.0.0.1:8234`. PostgreSQL has no published port.
- Check [health and revision](https://seats.khoipn.com/healthz) against the deployed commit. For a failed switch, inspect `/opt/seats/release.log`. The script restores the previous healthy image if available. This doesn't roll back database changes. Never use `docker compose down -v` for rollback: it removes the data volume.
