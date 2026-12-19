import assert from 'node:assert/strict'
import test from 'node:test'
import { chromium } from 'playwright-core'

const button = (page, name) => page.getByRole('button', { name, exact: true })

async function cancel(page) {
  await button(page, 'Cancel reservation').click()
  await button(page, 'Confirm cancellation').click()
  await page.getByText('Registration canceled.', { exact: true }).waitFor()
}

test('a stale last-seat signup is waitlisted, then promoted with cancellation rights', async t => {
  const browser = await chromium.launch({ channel: 'chrome' })
  t.after(() => browser.close())

  const host = await browser.newPage()
  const title = `Choir practice ${Date.now()}`
  const date = new Date(Date.now() + 2 * 86_400_000).toISOString().slice(0, 10)
  await host.goto('http://127.0.0.1:8080/')
  await host.getByLabel('Event title').fill(title)
  await host.getByLabel('Date').fill(date)
  await host.getByLabel('Start time').fill('12:00')
  await host.getByLabel('Capacity').fill('1')
  await button(host, 'Create event').click()
  await host.getByRole('heading', { name: title }).waitFor()
  await button(host, 'Copy link').click({ trial: true })

  // Each browser.newPage() has its own cookies. Both guests open the link before either books.
  const first = await browser.newPage()
  const second = await browser.newPage()
  for (const [page, name] of [[first, 'Alex'], [second, 'Sam']]) {
    await page.goto(host.url())
    await page.getByText('1 seat left out of 1', { exact: true }).waitFor()
    await page.getByLabel('Name').fill(name)
    await page.getByLabel('Email').fill(`${name}@example.test`)
  }

  await button(first, 'Reserve a seat').click()
  await first.getByText('Alex · Seat confirmed', { exact: true }).waitFor()
  await button(second, 'Reserve a seat').click()
  await second.getByText('Sam · Waitlist #1', { exact: true }).waitFor()
  assert.equal(await button(second, 'Cancel reservation').count(), 0)

  await cancel(first)
  await second.reload()
  await second.getByText('Sam · Seat confirmed', { exact: true }).waitFor()
  await cancel(second)
  await second.getByText('1 seat left out of 1', { exact: true }).waitFor()
})
