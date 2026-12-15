const assert = require('node:assert/strict')

module.exports = async function checkBulkEdit(page, base, en, api) {
  const button = (name, scope = page) => scope.getByRole('button', { name, exact: true })
  const bar = page.locator('.bulk-bar')
  const all = bar.getByRole('checkbox')
  const rows = page.locator('.list-item')
  const checks = rows.getByRole('checkbox')
  const dialog = page.getByRole('dialog')
  const submit = async (name, scope) => {
    const response = page.waitForResponse(
      (r) => r.url() === base + '/api/videos/bulk-edit' && r.request().method() === 'POST',
    )
    await button(name, scope).click()
    assert.equal((await response).status(), 200)
  }
  const grid = async () => {
    await button(en.grid).click()
    await page.locator('.video-item:not(.list-item)').first().waitFor()
    assert.equal(await page.locator('.bulk-bar, .video-check').count(), 0)
  }

  // Give only the first video a private tag to catch accidental replacement.
  const snapshot = async () => (await api('/videos?sort=added&order=desc')).items
  const before = await snapshot()
  const keep = 'Bulk test private'
  const tag = 'Bulk test shared'
  await api('/videos/' + before[0].id, { tags: [...before[0].tags, keep] }, 'PATCH')
  await page.reload()
  await button(en.list).click()
  await all.check()
  assert.ok(await checks.nth(3).isChecked())
  await bar.getByText(en['bulk.selected'].replace('{count}', String(before.length))).waitFor()
  await grid()
  await button(en.list).click()
  await checks.first().waitFor()
  assert.equal(await rows.locator('input:checked').count(), 0)
  await checks.first().check()
  await button(en['filter.available']).click()
  await button(en['bulk.page'], bar).waitFor()
  assert.equal(await rows.locator('input:checked').count(), 0)
  await button(en['filter.available']).click()
  await page.waitForURL((url) => !url.searchParams.has('available'))
  await checks.first().click()
  await checks.nth(2).click({ modifiers: ['Shift'] })
  assert.equal(await rows.locator('input:checked').count(), 3)
  assert.ok(await all.evaluate((el) => el.indeterminate))
  const desktop = page.viewportSize()
  await page.setViewportSize({ width: 320, height: 720 })
  assert.ok(await bar.evaluate((el) => el.scrollWidth <= el.clientWidth))
  await page.setViewportSize(desktop)

  const verify = async (shared, favorite) => {
    const after = await snapshot()
    assert.equal(after.length, before.length)
    for (const [i, original] of before.entries()) {
      const tags = [...original.tags]
      if (i === 0) tags.push(keep)
      if (shared && i < 3) tags.push(tag)
      assert.equal(after[i].id, original.id)
      assert.equal(after[i].title, original.title)
      assert.deepEqual(after[i].tags.sort(), tags.sort())
      assert.equal(after[i].is_favorite, i < 3 ? favorite : original.is_favorite)
    }
  }
  await button(en['bulk.add'], bar).click()
  const input = dialog.getByLabel(en.tags, { exact: true })
  await input.fill(tag)
  await input.press('Enter')
  await submit(en['filter.apply'], dialog)
  await dialog.waitFor({ state: 'hidden' })
  await verify(true, false)
  await submit(en.like, bar)
  await verify(true, true)
  await submit(en.unlike, bar)
  await verify(true, false)
  await button(en['bulk.remove'], bar).click()
  await dialog.getByLabel(en.searchTags).fill('shared')
  assert.equal(await dialog.getByRole('checkbox', { name: keep, exact: true }).count(), 0)
  await dialog.getByRole('checkbox', { name: tag, exact: true }).check()
  await submit(en['filter.apply'], dialog)
  await dialog.waitFor({ state: 'hidden' })
  await verify(false, false)

  await grid()
  for (const item of (await api('/tags/manage?q=Bulk+test')).items) {
    if (item.name === keep || item.name === tag)
      await api('/tags/' + item.id, { expected_name: item.name }, 'DELETE')
  }
  await page.goto(base + '/')
}
