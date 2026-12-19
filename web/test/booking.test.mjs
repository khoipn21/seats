import assert from 'node:assert/strict'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import { chromium } from 'playwright-core'

const baseURL = 'http://127.0.0.1:8080'
const username = process.env.SEATS_E2E_USERNAME
const password = process.env.SEATS_E2E_PASSWORD

const button = (page, name) => page.getByRole('button', { name, exact: true })
const text = (page, value) => page.getByText(value, { exact: true })

function requireFixture() {
  if (!username || !password) {
    throw new Error('Set SEATS_E2E_USERNAME and SEATS_E2E_PASSWORD to run the live browser fixture.')
  }
}

async function signIn(page) {
  await page.goto(`${baseURL}/organizer`)
  await page.getByLabel('Username', { exact: true }).fill(username)
  await page.getByLabel('Password', { exact: true }).fill(password)
  await button(page, 'Sign in').click()
  await page.getByRole('heading', { name: 'My events', exact: true }).waitFor()
}

async function openGuest(context, eventURL) {
  const page = await context.newPage()
  await page.goto(eventURL)
  await text(page, 'Live').waitFor()
  return page
}

async function cancel(page) {
  await button(page, 'Cancel reservation').click()
  await button(page, 'Confirm cancellation').click()
  await text(page, 'Registration canceled.').waitFor()
}

test('authenticated creation, guest profiles, live roster, promotion, draft preservation and reconnect', async t => {
  requireFixture()

  const browser = await chromium.launch({ channel: 'chrome' })
  t.after(() => browser.close())

  const ownerContext = await browser.newContext()
  const owner = await ownerContext.newPage()
  await signIn(owner)
  await owner.getByRole('link', { name: 'New event', exact: true }).click()

  const title = `Choir practice ${Date.now()}`
  const date = new Date(Date.now() + 2 * 86_400_000).toISOString().slice(0, 10)
  await owner.getByLabel('Event title', { exact: true }).fill(title)
  await owner.getByLabel('Date', { exact: true }).fill(date)
  await owner.getByLabel('Start time', { exact: true }).fill('12:00')
  await owner.getByLabel('Capacity', { exact: true }).fill('1')
  await button(owner, 'Create event').click()
  await owner.getByRole('heading', { name: title, exact: true }).waitFor()

  const viewEvent = owner.getByRole('link', { name: 'View event', exact: true })
  await viewEvent.waitFor()
  const eventURL = new URL(await viewEvent.getAttribute('href'), baseURL).href
  const eventId = new URL(eventURL).pathname.split('/').pop()
  assert.ok(eventId)

  const firstContext = await browser.newContext()
  const secondContext = await browser.newContext()
  const draftContext = await browser.newContext()
  const reconnectActorContext = await browser.newContext()

  const first = await openGuest(firstContext, eventURL)
  const second = await openGuest(secondContext, eventURL)
  await first.getByLabel('Name', { exact: true }).fill('Alex')
  await first.getByLabel('Email', { exact: true }).fill('alex@example.test')
  await second.getByLabel('Name', { exact: true }).fill('Sam')
  await second.getByLabel('Email', { exact: true }).fill('sam@example.test')

  // Hold a real second registration request while the first guest takes the seat.
  // This keeps the old stale-button race meaningful without faking an API response.
  let releaseSecond
  const secondGate = new Promise(resolve => { releaseSecond = resolve })
  const registrationRoute = async route => {
    if (route.request().method() !== 'POST') return route.continue()
    await secondGate
    await route.continue()
  }
  await second.route('**/api/events/*/registrations', registrationRoute)
  const secondRequest = second.waitForRequest(request =>
    request.url().includes(`/api/events/${eventId}/registrations`) && request.method() === 'POST')
  const secondSubmit = button(second, 'Reserve a seat').click()
  await secondRequest

  await button(first, 'Reserve a seat').click()
  await text(first, 'Alex · Seat confirmed').waitFor()
  await owner.getByText('Alex', { exact: true }).waitFor()
  releaseSecond()
  await secondSubmit
  await second.unroute('**/api/events/*/registrations', registrationRoute)
  await text(second, 'Sam · Waitlist #1').waitFor()
  await owner.getByText('Sam', { exact: true }).waitFor()
  await owner.getByText('Waitlist (1)', { exact: true }).waitFor()

  // A third profile keeps a typed draft while remote cancellation and promotion update it.
  const draft = await openGuest(draftContext, eventURL)
  const draftName = draft.getByLabel('Name', { exact: true })
  const draftEmail = draft.getByLabel('Email', { exact: true })
  await draftName.fill('Taylor')
  // A busy event may keep invalidating a slow read. Show the conflict and
  // unlock the form before that read completes, then catch up with promotion.
  const rosterURL = `${baseURL}/api/events/${eventId}`
  const captured = Promise.withResolvers()
  const releaseRead = Promise.withResolvers()
  await draft.route(rosterURL, async route => {
    captured.resolve(route.fetch({ timeout: 5000 }))
    await releaseRead.promise
    await route.fulfill({ response: await captured.promise })
  }, { times: 1 })
  await draftEmail.fill('alex@example.test')

  let secondNavigations = 0
  second.on('framenavigated', () => { secondNavigations += 1 })
  const secondURL = second.url()
  try {
    await Promise.all([
      draft.waitForRequest(rosterURL, { timeout: 5000 }),
      button(draft, 'Join waitlist').click(),
    ])
    const before = await (await captured.promise).json()
    assert.equal(before.attendees[0].name, 'Alex')
    await draft.getByRole('alert').filter({ hasText: /already registered/i }).waitFor({ timeout: 3000 })
    assert.equal(await draftEmail.isEnabled(), true)
    await draftEmail.fill('taylor@example.test')
    await draft.getByRole('alert').waitFor({ state: 'hidden' })
    await cancel(first)
  } finally {
    releaseRead.resolve()
  }
  await text(second, 'Seat confirmed').waitFor()
  await text(second, 'Promoted from the waitlist.').waitFor()
  assert.equal(second.url(), secondURL)
  assert.equal(secondNavigations, 0, 'promotion should not navigate or reload the guest page')
  assert.equal(await draftName.inputValue(), 'Taylor')
  assert.equal(await draftEmail.inputValue(), 'taylor@example.test')
  await text(draft, 'Waitlist (0)').waitFor()
  await text(draft, 'Alex').waitFor({ state: 'hidden' })
  await text(draft, 'Sam').waitFor()
  await text(owner, 'Waitlist (0)').waitFor()
  await text(owner, 'Alex').waitFor({ state: 'hidden' })
  await text(owner, 'Sam').waitFor()

  await cancel(second)
  await text(second, '1 seat left out of 1').waitFor()
  assert.equal(await draftName.inputValue(), 'Taylor')
  assert.equal(await draftEmail.inputValue(), 'taylor@example.test')
  await button(draft, 'Reserve a seat').click()
  await text(draft, 'Taylor · Seat confirmed').waitFor()
  await owner.getByText('Taylor', { exact: true }).waitFor()

  // Go offline after the event is live, commit a change in another real profile,
  // then require the reconnect path to reconcile the missed waitlist update.
  let draftNavigations = 0
  draft.on('framenavigated', () => { draftNavigations += 1 })
  await draftContext.setOffline(true)
  await text(draft, 'Reconnecting').waitFor()

  const reconnectActor = await openGuest(reconnectActorContext, eventURL)
  await reconnectActor.getByLabel('Name', { exact: true }).fill('Riley')
  await reconnectActor.getByLabel('Email', { exact: true }).fill('riley@example.test')
  await button(reconnectActor, 'Join waitlist').click()
  await text(reconnectActor, 'Riley · Waitlist #1').waitFor()
  await owner.getByText('Riley', { exact: true }).waitFor()

  await draftContext.setOffline(false)
  await text(draft, 'Live').waitFor()
  await text(draft, 'Waitlist (1)').waitFor()
  const draftWaitlist = draft.locator('section').filter({
    has: draft.getByRole('heading', { name: 'Waitlist (1)', exact: true }),
  })
  await draftWaitlist.getByText('Riley', { exact: true }).waitFor()
  assert.equal(draftNavigations, 0, 'reconnect should reconcile in place without a page reload')
})

test('a fast guest clock cannot leave signup open after the server cutoff', async t => {
  requireFixture()
  const browser = await chromium.launch({ channel: 'chrome' })
  t.after(() => browser.close())
  const host = await browser.newContext()
  await signIn(await host.newPage())
  const guest = await browser.newPage()
  await guest.clock.setFixedTime(new Date(Date.now() + 60_000))
  const response = await host.request.post(`${baseURL}/api/events`, {
    data: { title: 'Short rehearsal', startsAt: new Date(Date.now() + 4000).toISOString(), capacity: 1 },
  })
  assert.equal(response.status(), 201)
  const { id } = await response.json()
  await guest.goto(`${baseURL}/e/${id}`)
  await button(guest, 'Reserve a seat').waitFor({ timeout: 3500 })
  await guest.getByText('The event has started.', { exact: false }).waitFor({ timeout: 7000 })
  assert.equal(await button(guest, 'Reserve a seat').count(), 0)
})

test('rich event content, thumbnail removal, live updates and guest draft preservation', async t => {
  requireFixture()
  const browser = await chromium.launch({ channel: 'chrome' })
  t.after(() => browser.close())

  const ownerContext = await browser.newContext()
  const owner = await ownerContext.newPage()
  await signIn(owner)
  await owner.getByRole('link', { name: 'New event', exact: true }).click()

  const title = `Rich rehearsal ${Date.now()}`
  const date = new Date(Date.now() + 2 * 86_400_000).toISOString().slice(0, 10)
  await owner.getByLabel('Event title', { exact: true }).fill(title)
  await owner.getByLabel('Date', { exact: true }).fill(date)
  await owner.getByLabel('Start time', { exact: true }).fill('12:00')
  await owner.getByLabel('Capacity', { exact: true }).fill('2')

  const description = owner.getByRole('textbox', { name: 'Description', exact: true })
  await description.fill('Bring water and arrive early.')
  await description.press('Control+A')
  await button(owner, 'Bold').click()
  await button(owner, 'Italic').click()
  await button(owner, 'Underline').click()
  await button(owner, 'Bulleted list').click()
  await button(owner, 'Numbered list').click()
  await owner.getByLabel('Event thumbnail', { exact: true }).setInputFiles(
    fileURLToPath(new URL('../public/chairs.webp', import.meta.url)),
  )
  await button(owner, 'Create event').click()
  await owner.getByRole('heading', { name: title, exact: true }).waitFor()

  const viewEvent = owner.getByRole('link', { name: 'View event', exact: true })
  const eventURL = new URL(await viewEvent.getAttribute('href'), baseURL).href
  const guestContext = await browser.newContext()
  const guest = await openGuest(guestContext, eventURL)
  await text(guest, 'Bring water and arrive early.').waitFor()
  const thumbnail = guest.locator('img[src*="/thumbnail/"]')
  await thumbnail.waitFor()
  const rendered = guest.getByRole('region', { name: 'Event description' })
  await rendered.locator('ol li strong').filter({ hasText: 'Bring water and arrive early.' }).waitFor()
  await thumbnail.evaluate(image => image.decode())
  assert.ok(await thumbnail.evaluate(image => image.naturalWidth > 0), 'thumbnail should load pixels')

  const draftName = guest.getByLabel('Name', { exact: true })
  const draftEmail = guest.getByLabel('Email', { exact: true })
  await draftName.fill('Draft guest')
  await draftEmail.fill('draft@example.test')

  await button(owner, 'Edit details').click()
  const editedDescription = owner.getByRole('textbox', { name: 'Description', exact: true })
  await editedDescription.fill('Updated rehearsal details.')
  await button(owner, 'Remove thumbnail').click()
  await button(owner, 'Save changes').click()
  await text(owner, 'Changes saved.').waitFor()

  await text(guest, 'Updated rehearsal details.').waitFor()
  await thumbnail.waitFor({ state: 'detached' })
  assert.equal(await draftName.inputValue(), 'Draft guest')
  assert.equal(await draftEmail.inputValue(), 'draft@example.test')

  await guest.reload()
  await text(guest, 'Updated rehearsal details.').waitFor()
  assert.equal(await guest.locator('img[src*="/thumbnail/"]').count(), 0)
})

test('public directory preserves its URL, opens an event, and tracks publishing live', async t => {
  requireFixture()
  const browser = await chromium.launch({ channel: 'chrome' })
  t.after(() => browser.close())

  const ownerContext = await browser.newContext()
  const owner = await ownerContext.newPage()
  await signIn(owner)

  const title = `Directory rehearsal ${Date.now()}`
  const response = await owner.request.post(`${baseURL}/api/events`, {
    data: {
      title,
      startsAt: new Date(Date.now() + 2 * 86_400_000).toISOString(),
      capacity: 1,
      listed: true,
    },
  })
  assert.equal(response.status(), 201)
  const { id } = await response.json()
  assert.ok(id)

  const home = await browser.newPage()
  await home.goto(`${baseURL}/`)
  assert.equal(new URL(home.url()).pathname, '/')
  const registerLink = home.getByRole('link', {
    name: new RegExp(`(?=.*${title})(?=.*1 seat left)(?=.*Register)`),
  })
  await registerLink.waitFor()
  assert.equal(await registerLink.getAttribute('href'), `/e/${id}`)

  await registerLink.click()
  await home.getByRole('heading', { name: title, exact: true }).waitFor()
  assert.equal(new URL(home.url()).pathname, `/e/${id}`)
  await home.goBack()
  await home.getByRole('heading', { name: 'Upcoming events', exact: true }).waitFor()
  assert.equal(new URL(home.url()).pathname, '/')
  await registerLink.waitFor()

  const guestContext = await browser.newContext()
  const guest = await guestContext.newPage()
  await guest.goto(`${baseURL}/e/${id}`)
  await text(guest, 'Live').waitFor()
  await guest.getByLabel('Name', { exact: true }).fill('Directory guest')
  await guest.getByLabel('Email', { exact: true }).fill(`directory-${Date.now()}@example.test`)
  await button(guest, 'Reserve a seat').click()
  await text(guest, 'Directory guest · Seat confirmed').waitFor()
  await registerLink.waitFor({ state: 'hidden' })
  const waitlistLink = home.getByRole('link', {
    name: new RegExp(`(?=.*${title})(?=.*Join waitlist)`),
  })
  await waitlistLink.waitFor()

  await owner.goto(`${baseURL}/organizer/events/${id}`)
  await owner.getByRole('heading', { name: title, exact: true }).waitFor()
  await button(owner, 'Edit details').click()
  const listed = owner.getByLabel('Publish on homepage', { exact: true })
  await listed.waitFor()
  assert.equal(await listed.isChecked(), true)
  await listed.uncheck()
  await button(owner, 'Save changes').click()
  await text(owner, 'Changes saved.').waitFor()
  await waitlistLink.waitFor({ state: 'hidden' })

  await button(owner, 'Edit details').click()
  await listed.check()
  await button(owner, 'Save changes').click()
  await text(owner, 'Changes saved.').waitFor()
  await waitlistLink.waitFor()
})
