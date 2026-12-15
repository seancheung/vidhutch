const assert = require('node:assert/strict')

module.exports = async function checkOrganize(page, base, en, api) {
  const size = page.viewportSize()
  const nav = (name) => page.locator('nav').getByRole('link', { name, exact: true }).click()
  const button = (name, scope = page) => scope.getByRole('button', { name, exact: true })
  const source = 'Trail clips'
  const target = 'Trail footage'
  const [first, second] = (await api('/videos?available=1&limit=2')).items
  const video = '/videos/' + first.id
  const other = '/videos/' + second.id
  await api(video, { tags: [...first.tags, source] }, 'PATCH')
  await api(other, { tags: [...second.tags, source, target] }, 'PATCH')
  await nav(en.tags)
  await button(en.mergeTagNamed.replace('{name}', source)).click()
  const dialog = page.getByRole('dialog', { name: en.mergeTag })
  await dialog.getByLabel(en['mergeTag.target']).fill('footage')
  await dialog.getByText(target, { exact: true }).click()
  const result = dialog.locator('dl > div').filter({ hasText: en['mergeTag.result'] })
  await result.getByText(en['total.other'].replace('{count}', '2'), { exact: true }).waitFor()
  await button(en['mergeTag.submit'], dialog).click()
  await dialog.waitFor({ state: 'hidden' })
  for (const v of [first, second]) {
    const tags = (await api('/videos/' + v.id)).tags
    assert.deepEqual(tags.sort(), [...v.tags, target].sort())
  }
  const merged = (await api('/tags/manage?q=Trail')).items
  assert.deepEqual(
    merged.map((tag) => tag.name),
    [target],
  )
  await api('/tags/' + merged[0].id, { expected_name: target }, 'DELETE')

  const markers = video + '/markers'
  const add = (name, position_ms) => api(markers, { name, position_ms, generate_thumbnail: false })
  const start = await add('Mountain pass', 1500)
  const end = await add('Mountain summit', 3250)
  await nav(en.markers)
  const grid = page.locator('.marker-grid')
  await grid.getByText('Mountain pass', { exact: true }).waitFor()
  await grid.getByText('Mountain summit', { exact: true }).waitFor()
  await page.setViewportSize({ width: 390, height: 844 })
  const search = page.getByRole('textbox', { name: en['browseMarkers.search'] })
  await search.fill('summit')
  await page.getByText(en['browseMarkers.count.one'].replace('{count}', '1'), { exact: true }).waitFor()
  await grid.getByText('00:03.250').waitFor()
  for (const part of ['.marker-browser', '.marker-browser .results', '.marker-grid']) {
    assert.ok(await page.locator(part).evaluate((el) => el.scrollWidth <= el.clientWidth + 1), part)
  }
  await button(en.openExternal + ' · Mountain summit').click()
  await page.getByRole('menuitem', { name: en.mpv + ' · ' + en.fromMarker, exact: true }).waitFor()
  await page.keyboard.press('Escape')
  const selection = page.url()
  await grid.getByText('Mountain summit', { exact: true }).click()
  await page.waitForURL(base + video + '?marker=' + end.id)
  await page.waitForFunction(() => {
    const value = document.querySelector('.vh-timeline [role="slider"]')?.getAttribute('aria-valuenow')
    return value && Math.abs(Number(value) - 3250) < 500
  })
  await button(en.backMarkers).click()
  await page.waitForURL(selection)
  await grid.getByText('Mountain summit', { exact: true }).waitFor()
  assert.equal(await search.inputValue(), 'summit')
  assert.equal(await grid.getByRole('link').count(), 1)
  await page.setViewportSize(size)
  await nav(en.home)
  const snapshot = await api(video)
  for (const { id } of [start, end]) {
    const revision = snapshot.markers.find((m) => m.id === id).updated_at
    await api(markers + '/' + id, { revision, version: snapshot.source_version }, 'DELETE')
  }
}
