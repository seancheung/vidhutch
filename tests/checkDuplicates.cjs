const assert = require('node:assert/strict')

module.exports = async function checkDuplicates(page, base, en) {
  const nav = (name) => page.locator('nav').getByRole('link', { name, exact: true }).click()
  const button = (name) => page.getByRole('button', { name, exact: true })
  const viewport = page.viewportSize()
  await nav(en.duplicates)
  await page.waitForURL(base + '/duplicates')
  const group = page.locator('.duplicate-group')
  await group.getByText(en['duplicate.possible'], { exact: true }).waitFor()
  assert.equal(await group.count(), 1)
  await group.getByText(en['total.other'].replace('{count}', '18'), { exact: true }).waitFor()
  await button(en['duplicate.showMore'].replace('{count}', '10')).click()
  assert.equal(await group.getByRole('link').count(), 18)
  await group.locator('.duplicate-image img').first().waitFor()
  assert.equal(await group.locator('code').count(), 0)
  await button(en['duplicate.verify']).click()
  const identical = group.getByText(en['duplicate.same'], { exact: true })
  await identical.waitFor()
  const hashes = await group
    .locator('.duplicate-file .exact-match')
    .evaluateAll((rows) => rows.map((r) => r.title))
  assert.equal(hashes.length, 18)
  assert.equal(new Set(hashes).size, 1)
  assert.match(hashes[0], /^SHA-256 · [0-9a-f]{64}$/)

  const first = group.getByRole('link').first()
  const url = base + (await first.getAttribute('href'))
  await first.click()
  await page.waitForURL(url)
  await button(en.backDuplicates).click()
  await page.waitForURL(base + '/duplicates')
  await identical.waitFor()
  try {
    await page.setViewportSize({ width: 390, height: 844 })
    await page.waitForFunction(() => {
      const node = document.querySelector('.duplicate-files')
      return node && getComputedStyle(node).gridTemplateColumns.split(' ').length === 1
    })
    for (const selector of ['.page.duplicates', '.duplicate-group', '.duplicate-files']) {
      assert.ok(await page.locator(selector).evaluate((el) => el.scrollWidth <= el.clientWidth), selector)
    }
  } finally {
    await page.setViewportSize(viewport)
  }
  await nav(en.home)
  await page.waitForURL(base + '/')
  await page.getByRole('heading', { name: en.home, level: 1, exact: true }).waitFor()
}
