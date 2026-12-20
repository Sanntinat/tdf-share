import { expect, test } from '@playwright/test'
import { accessToken, downloadFrom, fileRow, library, signIn } from './helpers'

// One file, from upload to deletion, seen through the browser by four people:
//
//   alice  legal, confidential clearance: the owner
//   bob    engineering: never allowed in
//   carol  finance, restricted clearance: allowed once alice shares with finance
//   dana   auditor: opens no file, reads the whole audit log
//
// The Postman collection checks the same rules at the API. These tests check
// what only a browser does: the Keycloak sign-in, choosing a file, the review
// step, real downloads, and that the pages run under their CSP without errors.

test.describe.configure({ mode: 'serial' })

const name = `nda-e2e-${Date.now()}.txt`
const content = 'CONFIDENTIAL\nNon-disclosure agreement between ACME S.A. and Initech.\nTerms of the settlement attached.\n'

test('alice uploads a contract: classified, reviewed, encrypted and listed', async ({ browser }) => {
  const alice = await signIn(browser, 'alice')
  const { page } = alice

  await page.locator('input[type="file"]').setInputFiles({ name, mimeType: 'text/plain', buffer: Buffer.from(content) })

  const review = page.getByRole('region', { name: `Who should open ${name}?` })
  await expect(review).toBeVisible()
  // The classifier rates it, and alice can raise the level but not lower it.
  await expect(review.getByRole('radio', { name: 'confidential' })).toBeChecked()
  await expect(review.getByRole('radio', { name: 'internal' })).toBeDisabled()
  // Her own department is picked for her.
  await expect(review.getByRole('checkbox', { name: 'Legal' })).toBeChecked()
  await expect(review.getByText('People cleared for confidential data in Legal can open it.')).toBeVisible()
  await expect(review.getByRole('list', { name: 'OpenTDF attributes on the file' })).toContainText('/attr/department/value/legal')

  await review.getByRole('button', { name: 'Encrypt and store' }).click()

  const row = fileRow(page, name)
  await expect(row).toBeVisible()
  await expect(row).toContainText('Yours')
  await expect(row).toContainText('confidential')

  expect(alice.problems).toEqual([])
  await alice.close()
})

test('alice gets back exactly what she uploaded, and the .tdf is a sealed archive', async ({ browser }) => {
  const alice = await signIn(browser, 'alice')
  const row = fileRow(alice.page, name)

  const plain = await downloadFrom(alice.page, () => row.getByRole('button', { name: 'Download' }).click())
  expect(plain.name).toBe(name)
  expect(plain.bytes.toString('utf8')).toBe(content)

  const tdf = await downloadFrom(alice.page, () => row.getByRole('button', { name: 'Encrypted .tdf' }).click())
  expect(tdf.name).toBe(`${name}.tdf`)
  // A TDF is a zip with the manifest and the encrypted payload: it starts
  // with the zip signature and the plain text is nowhere in it.
  expect(tdf.bytes.subarray(0, 2).toString('latin1')).toBe('PK')
  expect(tdf.bytes.includes(Buffer.from('Non-disclosure agreement'))).toBe(false)

  expect(alice.problems).toEqual([])
  await alice.close()
})

test('bob does not see it, and a direct link is refused', async ({ browser }) => {
  const bob = await signIn(browser, 'bob')
  await expect(library(bob.page)).toBeVisible()
  await expect(fileRow(bob.page, name)).toHaveCount(0)

  // Guessing the id does not help: the key access server refuses the key.
  const alice = await signIn(browser, 'alice')
  const files = await alice.page.request.get('/api/v1/files', { headers: { Authorization: `Bearer ${await accessToken(alice.page)}` } })
  const id = ((await files.json()) as { files: { id: string; name: string }[] }).files.find((f) => f.name === name)?.id
  expect(id).toBeTruthy()
  await alice.close()

  const res = await bob.page.request.get(`/api/v1/files/${id}/content`, {
    headers: { Authorization: `Bearer ${await accessToken(bob.page)}` },
  })
  expect(res.status()).toBe(403)
  expect(await res.text()).not.toContain('Non-disclosure agreement')

  expect(bob.problems).toEqual([])
  await bob.close()
})

test('carol only gets in after alice shares it with finance', async ({ browser }) => {
  const carol = await signIn(browser, 'carol')
  await expect(library(carol.page)).toBeVisible()
  await expect(fileRow(carol.page, name)).toHaveCount(0)

  const alice = await signIn(browser, 'alice')
  const row = fileRow(alice.page, name)
  await row.getByRole('button', { name: 'Change access' }).click()
  await row.getByRole('checkbox', { name: 'Finance' }).check()
  await row.getByRole('button', { name: 'Re-encrypt with new access' }).click()
  await expect(row.getByRole('button', { name: 'Re-encrypt with new access' })).toBeHidden()
  await expect(row).toContainText('Finance')
  expect(alice.problems).toEqual([])
  await alice.close()

  await carol.page.reload()
  const shared = fileRow(carol.page, name)
  await expect(shared).toContainText('From alice')
  // carol can open it but it is not hers to change or delete.
  await expect(shared.getByRole('button', { name: 'Change access' })).toHaveCount(0)
  await expect(shared.getByRole('button', { name: `Delete ${name}` })).toHaveCount(0)

  const plain = await downloadFrom(carol.page, () => shared.getByRole('button', { name: 'Download' }).click())
  expect(plain.bytes.toString('utf8')).toBe(content)

  expect(carol.problems).toEqual([])
  await carol.close()
})

test('dana, the auditor, sees the whole story and the chain checks out', async ({ browser }) => {
  const dana = await signIn(browser, 'dana')
  const { page } = dana

  // The auditor is not entitled to open anything.
  await expect(fileRow(page, name)).toHaveCount(0)

  await page.getByRole('navigation', { name: 'Sections' }).getByRole('link', { name: 'Activity' }).click()
  await expect(page.getByRole('heading', { name: 'Activity', level: 1 })).toBeVisible()

  const events = page.locator('li.event').filter({ hasText: name })
  for (const action of ['Encrypted and stored', 'Opened', 'Access denied', 'Changed who can open it']) {
    await expect(events.filter({ hasText: action }).first(), action).toBeVisible()
  }
  const denied = events.filter({ hasText: 'Access denied' }).first()
  await expect(denied).toHaveClass(/is-denied/)
  await expect(denied).toContainText('bob')

  await page.getByLabel('Only denied').check()
  await expect(denied).toBeVisible()
  await expect(page.locator('li.event:not(.is-denied)')).toHaveCount(0)

  await page.getByRole('button', { name: 'Verify the chain' }).click()
  await expect(page.getByRole('status')).toContainText('none was changed or removed')

  expect(dana.problems).toEqual([])
  await dana.close()
})

test('alice deletes it, and it is gone for carol too', async ({ browser }) => {
  const alice = await signIn(browser, 'alice')
  const row = fileRow(alice.page, name)
  await row.getByRole('button', { name: `Delete ${name}` }).click()
  await row.getByRole('button', { name: 'Delete file' }).click()
  await expect(fileRow(alice.page, name)).toHaveCount(0)
  expect(alice.problems).toEqual([])
  await alice.close()

  const carol = await signIn(browser, 'carol')
  await expect(library(carol.page)).toBeVisible()
  await expect(fileRow(carol.page, name)).toHaveCount(0)
  await carol.close()
})
