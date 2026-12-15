const { chromium } = require('playwright-core')
const { spawn, execFileSync } = require('node:child_process')
const { resolve, join, delimiter, dirname } = require('node:path')
const {
  mkdirSync,
  copyFileSync,
  readFileSync,
  mkdtempSync,
  renameSync,
  realpathSync,
  rmSync,
} = require('node:fs')
const assert = require('node:assert/strict')
const root = realpathSync(join(__dirname, '..'))
process.chdir(root)
const tmp = join(root, '.local')
mkdirSync(tmp, { recursive: true })
const dir = mkdtempSync(join(tmp, 'smoke-'))
const langs = ['en', 'zh-CN'].map((l) =>
  Object.assign(
    {},
    ...['locales', 'libraries', 'filters', 'player', 'duplicates', 'organize'].map((part) =>
      JSON.parse(readFileSync(join('web/src', part, l + '.json'))),
    ),
  ),
)
const [en, zh] = langs
const mounts = ['Video', 'Archive'].map((name) => join(dir, name))
const roots = [join(mounts[0], 'Home'), join(mounts[1], 'Travel'), join(mounts[1], 'Empty')]
for (const root of roots) mkdirSync(root, { recursive: true })
const suffix = process.env.TEST_HLS ? '.mkv' : '.mp4'
function makeClip(path, source) {
  execFileSync('ffmpeg', [
    '-nostdin',
    '-loglevel',
    'error',
    '-f',
    'lavfi',
    '-i',
    source,
    '-an',
    '-c:v',
    'libx264',
    '-threads',
    '2',
    '-preset',
    'ultrafast',
    '-pix_fmt',
    'yuv420p',
    path,
  ])
}
const clip = join(roots[0], 'A #1%' + suffix)
makeClip(clip, 'testsrc2=size=320x180:rate=24:duration=16')
for (let i = 0; i < 16; i++)
  copyFileSync(clip, join(roots[i % 2], (i ? 'B' + String(i).padStart(2, '0') : zh.home) + suffix))
copyFileSync(clip, join(roots[1], 'A #1%' + suffix))
const address = process.env.TEST_HLS ? '127.0.0.1:18770' : '127.0.0.1:18769'
const base = 'http://' + address
const server = spawn(
  resolve(process.argv[2] || 'bin/vidhutch'),
  [
    '-listen',
    address,
    '-data',
    join(dir, 'data'),
    '-cache',
    join(dir, 'cache'),
    '-media',
    mounts.join(delimiter),
  ],
  { windowsHide: true, stdio: 'inherit' },
)
const delay = (ms) => new Promise((r) => setTimeout(r, ms))
const api = async (path, data, method = 'POST') => {
  const response = await fetch(
    base + '/api' + path,
    data && {
      method,
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(data),
    },
  )
  const result = await response.json()
  assert.ok(response.ok, path + ' ' + JSON.stringify(result))
  return result
}
let browser, page
const errors = []
const img = async (n) => {
  if (process.env.SCREENSHOTS) {
    await delay(250)
    await page.screenshot({ path: '.local/' + n + '.png' })
  }
}
async function run() {
  browser = await chromium.launch({
    channel: process.env.BROWSER_CHANNEL || 'chrome',
    args: ['--disable-gpu'],
    headless: true,
  })
  const context = await browser.newContext({
    viewport: { width: 1366, height: 830 },
    colorScheme: 'light',
    locale: 'en-US',
  })
  page = await context.newPage()
  page.setDefaultTimeout(15000)
  let expectedConflict
  page.on('console', (m) => {
    if (expectedConflict && m.location().url === expectedConflict && m.text().includes('409')) return
    if (['error', 'warning'].includes(m.type())) {
      console.log('console', m.text(), m.location())
      if (m.type() === 'error') errors.push(m.text())
    }
  })
  page.on('pageerror', (e) => {
    errors.push(e.message)
    console.log(e.message)
  })
  const role = (role, name, scope = page) => scope.getByRole(role, { name, exact: true })
  const click = async (name, scope) => role('button', name, scope).first().click()
  const checkConflict = async (path, button, scope) => {
    expectedConflict = base + '/api' + path
    try {
      const response = page.waitForResponse(
        (r) => r.url() === expectedConflict && r.request().method() !== 'GET',
      )
      await click(button, scope)
      assert.equal((await response).status(), 409)
      await scope.getByText(en['error.conflict']).waitFor()
    } finally {
      expectedConflict = undefined
    }
  }
  const nav = async (label) => role('link', label, page.locator('nav')).click()
  const heading = (name) => page.getByRole('heading', { name, level: 1, exact: true })
  const videoAction = async (label) => {
    await click(en.more)
    await role('menuitem', label).click()
  }
  const checkLauncherHelp = async (lang) => {
    const help = role('dialog', lang.launcher)
    await help.getByText(lang.launcherHelp).waitFor()
    await help.getByText(lang.launcherStandard).waitFor()
    await help.getByText(lang.launcherFullTrust).waitFor()
    await help.getByText(base, { exact: true }).waitFor()
    await help.getByText(lang.launcherRetry).waitFor()
    assert.equal(await role('link', lang.libraries, help).count(), 0)
    await click(lang.close, help)
    await help.waitFor({ state: 'hidden' })
  }
  const switchWhileEditing = async (dialog, from, to) => {
    assert.equal(await role('combobox', from.language, dialog).count(), 0)
    assert.equal(await role('button', from.close, dialog).count(), 1)
    const tab = await context.newPage()
    try {
      await tab.goto(base + '/settings')
      await role('combobox', from.language, tab.locator('#preferences')).click()
      await role('option', to.native, tab).click()
      await role('button', to.close, page.getByRole('dialog')).waitFor()
    } finally {
      await tab.close()
    }
  }
  const openLibrary = async (library, action = en.edit, lang = en) => {
    await click(lang['lib.menu'].replace('{name}', library.name))
    await role('menuitem', action === lang['lib.delete'] ? lang.delete : action).click()
    const dialog = role('dialog', action === lang.edit ? lang['lib.edit'] : action)
    await dialog.waitFor()
    return dialog
  }
  const libraryTab = async (editor, label) => {
    await role('tab', label, editor).click()
    await role('tabpanel', label, editor).waitFor()
  }
  const checkLibraryTabs = async (editor) => {
    assert.equal(await role('tab', en['lib.sources'], editor).getAttribute('aria-selected'), 'true')
    await libraryTab(editor, en.settings)
    for (const key of ['thumbnail', 'lib.tagExtraction', 'lib.titleRules', 'lib.ignorePatterns']) {
      assert.equal(await role('button', en[key], editor).getAttribute('aria-expanded'), 'true')
    }
  }
  const pickFolder = async (editor, mount, folder, includeSubfolders = true, child) => {
    await click(en['lib.addFolder'], editor)
    const picker = role('dialog', en['lib.addFolder'])
    await click(mount, picker)
    await role('button', folder, picker).waitFor()
    if (folder === 'Travel') await img('folder-picker')
    await click(folder, picker)
    if (child) await role('button', child, picker).waitFor()
    else await picker.getByText(en['lib.noChildren']).waitFor()
    const recursive = role('switch', en['lib.includeSubfolders'], picker)
    assert.equal(await recursive.isChecked(), true)
    if (!includeSubfolders) await recursive.click()
    await click(en['lib.select'], picker)
    await picker.waitFor({ state: 'hidden' })
  }
  const saveLibrary = async (editor) => {
    await click(en.save, editor)
    await editor.waitFor({ state: 'hidden' })
  }
  const scope = (libraries, folders) => {
    const url = new URL(page.url())
    assert.equal(url.pathname, '/')
    const params = url.searchParams
    for (const [key, selection] of [
      ['library', libraries],
      ['root', folders],
    ]) {
      assert.deepEqual(params.getAll(key).sort(), selection.map((item) => String(item.id)).sort())
    }
  }
  const total = async (count) => {
    await page
      .locator('.heading')
      .getByText(en['total.other'].replace('{count}', String(count)), { exact: true })
      .waitFor()
  }
  const waitForTasks = async () => {
    for (let i = 0; i < 300; i++) {
      const data = await api('/summary')
      if (!data.queued && !data.running && !data.failed) return
      if (data.failed) break
      await delay(100)
    }
    assert.fail(JSON.stringify(await api('/jobs')))
  }
  const checkSwitchHint = async (scope, label, text) => {
    const toggle = role('switch', label, scope)
    const hint = scope.getByText(text, { exact: true })
    const id = await hint.getAttribute('id')
    assert.ok(id)
    assert.equal(await toggle.getAttribute('aria-describedby'), id)
    return toggle
  }
  const checkPlaybackResolution = async (video) => {
    await page.goto(base + '/videos/' + video.id)
    const player = role('region', en['player.player'])
    const timeline = role('slider', en['player.timeline'], player)
    const menu = role('button', en['player.resolution'], player)
    const option = (label) => role('menuitemradio', label)
    const openMenu = async (selected) => {
      await menu.click()
      assert.equal(await option(selected).getAttribute('aria-checked'), 'true')
    }
    const choose = async (limit) => {
      const request = page.waitForRequest(
        (req) => req.method() === 'POST' && req.url() === base + '/api/playback/sessions',
      )
      await option(limit ? limit + 'p' : en.originalResolution).click()
      const payload = (await request).postDataJSON()
      assert.equal(payload.max_resolution, limit)
      assert.ok(payload.start_ms >= 4750)
    }
    const checkFrame = async (height, mode, paused) => {
      await page.waitForFunction(
        ({ height, paused }) => {
          const v = document.querySelector('video')
          return v?.readyState >= 2 && !v.seeking && v.videoHeight === height && v.paused === paused
        },
        { height, paused },
      )
      const session = (await api('/playback/sessions')).find((s) => s.video_id === video.id)
      assert.equal(session.mode, mode)
      const ms = Number(await timeline.getAttribute('aria-valuenow'))
      assert.ok(paused ? Math.abs(ms - 5000) < 250 : ms >= 5000)
    }
    await player.press('ArrowRight')
    await checkFrame(720, 'direct', true)
    await openMenu('720p')
    await img('player-resolution')
    await choose(480)
    await checkFrame(480, 'video', true)
    assert.equal((await api('/settings'))['transcode.max_resolution'], 720)
    await player.press('Space')
    await page.waitForFunction(
      (slider) => Number(slider.getAttribute('aria-valuenow')) > 5250,
      await timeline.elementHandle(),
    )
    await openMenu('480p')
    await choose(0)
    await checkFrame(720, 'direct', false)
    await page.waitForFunction(() => document.querySelector('video').currentTime > 5.5)
    await player.press('Space')
    await openMenu(en.originalResolution)
    assert.equal((await api('/settings'))['transcode.max_resolution'], 720)
    await page.reload()
    await openMenu('720p')
    await page.keyboard.press('Escape')
    await nav(en.libraries)
  }
  const checkFilenameRules = async (library, source) => {
    const samples = join(mounts[1], 'Clips')
    mkdirSync(samples)
    const addClip = (name) => copyFileSync(source, join(samples, 'Camera-' + name + suffix))
    addClip('Harbor.coast')
    makeClip(join(samples, 'Camera-Lake.mp4'), 'testsrc2=size=1280x720:rate=12:duration=12')
    const setup = await openLibrary(library)
    await pickFolder(setup, mounts[1], 'Clips')
    await saveLibrary(setup)
    const scan = async () => {
      await api('/scan-runs', { library_id: library.id })
      await waitForTasks()
    }
    const videos = async () => (await api('/videos?library=' + library.id)).items
    const titles = async () => (await videos()).map((video) => video.title).sort()
    await scan()
    const harbor = (await videos()).find((video) => video.title === 'Camera-Harbor.coast')
    assert.deepEqual(harbor.tags, [])
    await api('/videos/' + harbor.id, { title: 'Favorite harbor', tags: ['vacation'] }, 'PATCH')
    const tagPattern = '\\.([a-z0-9]+)$'
    const tagAuto = (scope) => role('switch', en['lib.tagAuto'], scope)
    const checkTagMode = async (scope, mode) => {
      const section = role('button', en['lib.tagExtraction'], scope)
      assert.equal(await section.locator('.count').innerText(), en[mode])
      assert.ok(await scope.getByLabel(en['lib.tagPattern']).isEditable())
      const automatic = mode === 'lib.tagAutomatic'
      assert.equal(await tagAuto(scope).isChecked(), automatic)
      const autoHint =
        mode === 'lib.tagDisabled'
          ? 'lib.tagDisabledHint'
          : automatic
            ? 'lib.tagAutoHint'
            : 'lib.tagManualHint'
      await checkSwitchHint(scope, en['lib.tagAuto'], en[autoHint])
      await checkSwitchHint(
        scope,
        en['lib.tagRemove'],
        en[automatic ? 'lib.tagRemoveHint' : 'lib.tagKeepHint'],
      )
      for (const control of [
        tagAuto(scope),
        role('switch', en['lib.tagRemove'], scope),
        scope.getByLabel(en['lib.tagExclusion']),
      ])
        assert.equal(await control.isDisabled(), mode === 'lib.tagDisabled')
    }

    const editor = await openLibrary(library)
    await libraryTab(editor, en.settings)
    await click(en.thumbnail, editor)
    await click(en['lib.tagExtraction'], editor)
    const rules = [
      { mode: 'text', pattern: 'Camera-', replacement: 'Scene-' },
      { mode: 'regex', pattern: '^Scene-([A-Za-z]+)$', replacement: 'Trip • $1' },
    ]
    for (const rule of rules) {
      await click(en['lib.addRule'], editor)
      const row = editor.locator('.lib-title-rule').last()
      const pattern = row.getByLabel(en['lib.rulePattern'])
      if (rule.mode === 'regex') {
        await role('combobox', en['lib.ruleMode'], row).click()
        await role('option', en['lib.ruleRegex']).click()
        await pattern.fill('[')
        await row.getByRole('alert').waitFor()
        assert.ok(await role('button', en.save, editor).isDisabled())
      }
      await pattern.fill(rule.pattern)
      await row.getByLabel(en['lib.ruleReplacement']).fill(rule.replacement)
    }
    const patterns = editor.getByLabel(en['lib.rulePattern'])
    await click(en['lib.ruleDown'], editor.locator('.lib-title-rule').first())
    assert.equal(await patterns.first().inputValue(), rules[1].pattern)
    await click(en['lib.ruleUp'], editor.locator('.lib-title-rule').last())
    assert.equal(await patterns.first().inputValue(), rules[0].pattern)
    await patterns.last().scrollIntoViewIfNeeded()
    await img('title-rules')
    await click(en['lib.titleRules'], editor)
    await click(en['lib.tagExtraction'], editor)
    const pattern = editor.getByLabel(en['lib.tagPattern'])
    assert.equal(await pattern.inputValue(), '')
    await checkTagMode(editor, 'lib.tagDisabled')
    await pattern.fill(tagPattern)
    await checkTagMode(editor, 'lib.manualOnly')
    await tagAuto(editor).click()
    await checkTagMode(editor, 'lib.tagAutomatic')
    assert.ok(await role('switch', en['lib.tagRemove'], editor).isChecked())
    const exclusion = editor.getByLabel(en['lib.tagExclusion'])
    assert.equal(await exclusion.inputValue(), '')
    const patternBox = await pattern.boundingBox()
    const exclusionBox = await exclusion.boundingBox()
    assert.equal(exclusionBox.x, patternBox.x)
    assert.ok(exclusionBox.y >= patternBox.y + patternBox.height)
    await exclusion.fill('x'.repeat(1025))
    await editor.getByText(en['lib.tagPatternLength']).waitFor()
    assert.ok(await role('button', en.save, editor).isDisabled())
    await exclusion.fill('^draft$')
    await editor.locator('.lib-tag-fields').scrollIntoViewIfNeeded()
    await img('tag-extraction')
    await saveLibrary(editor)
    const saved = await api('/libraries/' + library.id)
    assert.deepEqual(saved.title_rules, rules)
    assert.deepEqual(saved.tag_extraction, {
      ...library.tag_extraction,
      pattern: tagPattern,
      enabled: true,
      exclude_pattern: '^draft$',
    })
    addClip('Summit.alpine')
    await scan()
    assert.deepEqual(await titles(), ['Camera-Lake', 'Favorite harbor', 'Trip • Summit'])
    const summit = (await videos()).find((v) => v.title === 'Trip • Summit')
    assert.deepEqual(summit.tags, ['alpine'])
    const summitPath = '/videos/' + summit.id
    await api(summitPath, { title: 'Mountain view', tags: ['hiking'] }, 'PATCH')
    await page.goto(base + summitPath)
    const extractVideo = async (action, values, empty, screenshot) => {
      const preview = role('dialog', action)
      await videoAction(action)
      for (const value of values) await preview.getByText(value, { exact: true }).waitFor()
      await img(screenshot)
      const before = await api(summitPath)
      assert.equal(before.title, 'Mountain view')
      if (action === en.extractTags) assert.deepEqual(before.tags, ['hiking'])
      await click(action, preview)
      await preview.waitFor({ state: 'hidden' })
      await videoAction(action)
      await preview.getByText(empty, { exact: true }).waitFor()
      assert.ok(await role('button', action, preview).isDisabled())
      await page.keyboard.press('Escape')
      await preview.waitFor({ state: 'hidden' })
    }
    await extractVideo(en.extractTags, ['alpine'], en.noTagsToAdd, 'video-extract-tags')
    await role('link', 'alpine').waitFor()
    await extractVideo(
      en.extractTitle,
      ['Mountain view', 'Trip • Summit'],
      en.noTitleChanges,
      'video-extract-title',
    )
    await heading('Trip • Summit').waitFor()
    assert.deepEqual((await api(summitPath)).tags, ['alpine', 'hiking'])
    assert.deepEqual(await titles(), ['Camera-Lake', 'Favorite harbor', 'Trip • Summit'])
    assert.deepEqual((await api('/videos/' + harbor.id)).tags, ['vacation'])
    await nav(en.libraries)

    const extractLibrary = async (kind, updated, includeEdited = false) => {
      const action = kind === 'titles' ? en.extractTitles : en.extractTags
      const type = 'extract_' + kind
      const path = base + '/api/libraries/' + library.id + '/' + kind + '/'
      const before = (await api('/jobs')).total
      const requests = []
      const record = (req) => {
        if (req.url().startsWith(path)) requests.push(req)
      }
      page.on('request', record)
      const confirm = await openLibrary(library, action)
      const include = role('switch', en.includeEditedTitles, confirm)
      if (kind === 'titles') {
        assert.equal(await include.isChecked(), false)
        if (includeEdited) {
          await include.click()
          await confirm.getByText(en.overwriteEditedTitles).waitFor()
        }
      } else assert.equal(await include.count(), 0)
      await img('extract-' + kind + (includeEdited ? '-edited' : ''))
      assert.equal(requests.length, 0)
      await click(action, confirm)
      await confirm.waitFor({ state: 'hidden' })
      page.off('request', record)
      assert.deepEqual(
        requests.map((req) => [req.method(), req.url()]),
        [['POST', path + 'extract']],
      )
      assert.deepEqual(requests[0].postDataJSON(), kind === 'titles' ? { include_edited: includeEdited } : {})
      const { id } = await (await requests[0].response()).json()
      const link = role('link', en.viewJob.replace('{id}', id))
      await link.waitFor()
      assert.equal(page.url(), base + '/libraries')
      await waitForTasks()
      assert.equal((await api('/jobs')).total, before + 1)
      const [job] = (await api('/jobs?id=' + id)).items
      assert.deepEqual([job.id, job.type, job.target, job.status], [id, type, library.name, 'completed'])
      assert.deepEqual([job.processed_files, job.total_files, job.updated_files], [3, 3, updated])
      await link.click()
      await page.waitForURL(base + '/tasks?tab=queue&id=' + id)
      const row = page.locator('article.record')
      const progress = en.extractionProgress
        .replace('{processed}', 3)
        .replace('{total}', 3)
        .replace('{updated}', updated)
      for (const label of [en[type], library.name, en.completed, progress])
        await row.getByText(label, { exact: true }).waitFor()
      if (!includeEdited) await img('extract-' + kind + '-job')
      await nav(en.libraries)
    }
    await extractLibrary('titles', 1)
    assert.deepEqual(await titles(), ['Favorite harbor', 'Trip • Lake', 'Trip • Summit'])
    const cleared = await openLibrary(library)
    await libraryTab(cleared, en.settings)
    await checkTagMode(cleared, 'lib.tagAutomatic')
    await cleared.getByLabel(en['lib.tagPattern']).fill('   ')
    await checkTagMode(cleared, 'lib.tagDisabled')
    await saveLibrary(cleared)
    assert.equal((await api('/libraries/' + library.id)).tag_extraction.enabled, false)
    const checkDisabledMenu = async (button, titleAction) => {
      await click(button)
      assert.ok(await role('menuitem', en.extractTags).isDisabled())
      assert.ok(await role('menuitem', titleAction).isEnabled())
      await page.keyboard.press('Escape')
      await role('menuitem', en.extractTags).waitFor({ state: 'hidden' })
    }
    await page.goto(base + summitPath)
    await checkDisabledMenu(en.more, en.extractTitle)
    await nav(en.libraries)
    await checkDisabledMenu(en['lib.menu'].replace('{name}', library.name), en.extractTitles)
    const manual = await openLibrary(library)
    await libraryTab(manual, en.settings)
    await checkTagMode(manual, 'lib.tagDisabled')
    await manual.getByLabel(en['lib.tagPattern']).fill(tagPattern)
    await checkTagMode(manual, 'lib.manualOnly')
    await saveLibrary(manual)
    await extractLibrary('tags', 1)
    const extracted = await api('/videos/' + harbor.id)
    assert.equal(extracted.title, 'Favorite harbor')
    assert.deepEqual(extracted.tags, ['coast', 'vacation'])
    const reset = await openLibrary(library)
    await libraryTab(reset, en.settings)
    await tagAuto(reset).click()
    for (let i = 0; i < rules.length; i++) await click(en['lib.removeRule'], reset)
    await saveLibrary(reset)
    await extractLibrary('titles', 3, true)
    assert.deepEqual(await titles(), ['Camera-Harbor', 'Camera-Lake', 'Camera-Summit'])
    await checkPlaybackResolution((await videos()).find((v) => v.title === 'Camera-Lake'))
  }
  const clearButton = role('button', en.clearJobs, page.locator('.heading'))
  const clearJobs = async () => {
    await clearButton.click()
    const confirm = role('dialog', en.clearJobs)
    await click(en.clearJobs, confirm)
    await confirm.waitFor({ state: 'hidden' })
    await clearButton.waitFor({ state: 'hidden' })
    assert.equal((await api('/jobs')).total, 0)
  }
  await page.goto(base)
  await heading(en.home).waitFor()
  assert.equal(page.url(), base + '/')
  assert.equal(await page.locator('nav a[aria-current="page"]').innerText(), en.home)
  const homeLabel = role('link', en.home, page.locator('nav')).locator('span')
  const sidebarFits = (width) => {
    const sidebar = document.querySelector('aside').getBoundingClientRect()
    return (
      sidebar.width === width && document.querySelector('main').getBoundingClientRect().left === sidebar.right
    )
  }
  const animatesSidebar = () =>
    page.locator('.shell').evaluate((shell) => {
      const style = getComputedStyle(shell)
      const durations = style.transitionDuration.split(',')
      return style.transitionProperty
        .split(',')
        .some(
          (property, i) =>
            property.trim() === 'grid-template-columns' && parseFloat(durations[i % durations.length]) > 0,
        )
    })
  await page.emulateMedia({ reducedMotion: 'no-preference' })
  assert.ok(await animatesSidebar())
  await click(en.collapseSidebar)
  await homeLabel.waitFor({ state: 'hidden' })
  await page.waitForFunction(sidebarFits, 72)
  await page.reload()
  await role('button', en.expandSidebar).waitFor()
  assert.equal(await homeLabel.isVisible(), false)
  await click(en.expandSidebar)
  await homeLabel.waitFor()
  await page.waitForFunction(sidebarFits, 218)
  await page.emulateMedia({ reducedMotion: 'reduce' })
  assert.equal(await animatesSidebar(), false)
  await click(en.collapseSidebar)
  assert.ok(await page.evaluate(sidebarFits, 72))
  await click(en.expandSidebar)
  assert.ok(await page.evaluate(sidebarFits, 218))
  await page.emulateMedia({ reducedMotion: null })
  await page.getByText(en['filter.firstLibrary']).waitFor()
  assert.deepEqual(await api('/roots'), [])
  assert.deepEqual(await api('/libraries'), [])
  const mounted = await api('/mounts')
  assert.deepEqual(mounted.map((mount) => mount.path).sort(), [...mounts].sort())
  await img('empty')
  assert.equal((await api('/videos')).total, 0)
  assert.equal(await page.evaluate(() => getComputedStyle(document.documentElement).colorScheme), 'dark')
  assert.equal(await role('combobox', en.language, page.locator('aside')).count(), 0)
  await role('link', en.settings, page.locator('nav .sidebar-end')).click()
  await role('button', en.saveSettings).waitFor()
  const preferences = page.locator('#preferences')
  const idleQueue = en.queueState.replace('{running}', '0').replace('{queued}', '0')
  await role('combobox', en.queueConcurrency, preferences).waitFor()
  assert.equal(await role('switch', en.showTimelineMarkers, preferences).isChecked(), true)
  assert.equal(await role('switch', en.generateMarkerThumbnails, preferences).isChecked(), false)
  assert.equal(await role('switch', en.defaultMuted, preferences).isChecked(), false)
  assert.equal(await role('link', en.libraries, preferences).count(), 0)
  assert.equal(await preferences.getByText(idleQueue).count(), 0)
  assert.equal(await role('button', en.pause, preferences).count(), 0)
  assert.equal(await role('button', en.resume, preferences).count(), 0)
  assert.equal(await page.getByLabel(en.maxEdge).count(), 0)
  const defaults = await api('/settings')
  assert.ok(!Object.keys(defaults).some((key) => key.startsWith('thumbnail.')))
  assert.equal(defaults['transcode.max_resolution'], 0)
  assert.equal(defaults['hls.segment_duration'], 6)
  assert.equal(await role('combobox', en.segment, preferences).innerText(), '6')
  const maxResolution = role('combobox', en.maxResolution, preferences)
  assert.equal(await maxResolution.innerText(), en.originalResolution)
  await img('settings')
  assert.equal(await page.getByText(en.launcherHelp).count(), 0)
  await click(en.help, preferences)
  await checkLauncherHelp(en)
  assert.ok(await role('button', en.saveSettings).isDisabled())
  await maxResolution.click()
  for (const label of [en.originalResolution, '2160p', '1440p', '1080p', '720p', '480p'])
    await role('option', label).waitFor()
  await img('transcode-resolution')
  await role('option', '720p').click()
  await click(en.saveSettings)
  await page.getByText(en.saved, { exact: true }).waitFor()
  assert.equal((await api('/settings'))['transcode.max_resolution'], 720)
  await nav(en.libraries)
  await heading(en.libraries).waitFor()
  assert.equal(page.url(), base + '/libraries')
  assert.equal(await page.locator('nav a[aria-current="page"]').innerText(), en.libraries)
  await page.getByText(en['lib.empty']).waitFor()
  await click(en['lib.add'])
  const add = role('dialog', en['lib.add'])
  const checkThumbnailBadges = async (editor, lang, mode, grid = '1×1') => {
    const badges = role('button', lang.thumbnail, editor).locator('.count')
    assert.deepEqual(await badges.allTextContents(), [
      lang['lib.thumbnailMode.' + mode],
      grid + ' · ' + lang['format.jpeg'],
    ])
  }
  const checkCollapsedSettings = async (editor, lang = en) => {
    for (const label of [lang.thumbnail, lang['lib.ignorePatterns']])
      assert.equal(await role('button', label, editor).getAttribute('aria-expanded'), 'false')
    await checkThumbnailBadges(editor, lang, 'manual')
    assert.equal(await editor.getByLabel(lang.jpegQuality).count(), 0)
    assert.equal(await role('textbox', lang['lib.ignorePatterns'], editor).count(), 0)
  }
  const thumbnailMode = (scope) => role('combobox', en['lib.thumbnailMode'], scope)
  const setThumbnailMode = async (scope, mode) => {
    await thumbnailMode(scope).click()
    await role('option', en['lib.thumbnailMode.' + mode]).click()
    assert.equal(await thumbnailMode(scope).innerText(), en['lib.thumbnailMode.' + mode])
    await checkThumbnailBadges(scope, en, mode)
  }
  const toggleThumbnailFilters = async (scope, filterBlackFrames, deduplicateSimilar) => {
    await scope.getByText(en.sampleHint, { exact: true }).waitFor()
    for (const [key, initial] of [
      ['filterBlackFrames', filterBlackFrames],
      ['deduplicateSimilar', deduplicateSimilar],
    ]) {
      const toggle = await checkSwitchHint(scope, en[key], en[key + 'Hint'])
      assert.equal(await toggle.isChecked(), initial)
      await toggle.click()
      assert.equal(await toggle.isChecked(), !initial)
    }
  }
  const dialogHeight = (scope) => scope.evaluate((el) => el.offsetHeight)
  await role('button', en['lib.addFolder'], add).waitFor()
  const emptyHeight = await dialogHeight(add)
  await add.getByLabel(en['lib.name']).fill('Movies')
  await checkLibraryTabs(add)
  assert.equal(await add.getByLabel(en['lib.name']).inputValue(), 'Movies')
  assert.equal(await thumbnailMode(add).innerText(), en['lib.thumbnailMode.manual'])
  await checkThumbnailBadges(add, en, 'manual', '3×3')
  assert.equal(await add.getByLabel(en.maxEdge).inputValue(), '1080')
  assert.equal(await add.getByLabel(en.startOffset).inputValue(), '1')
  assert.equal(await add.getByLabel(en.endOffset).inputValue(), '1')
  assert.equal(await add.getByLabel(en.jpegQuality).inputValue(), '80')
  assert.equal(await dialogHeight(add), emptyHeight)
  await add.getByLabel(en.jpegQuality).fill('101')
  await click(en.thumbnail, add)
  await add.getByText(en.jpegQualityLimit).waitFor()
  await libraryTab(add, en['lib.sources'])
  assert.equal(await role('tab', en.settings, add).getAttribute('aria-invalid'), 'true')
  assert.ok(await role('button', en.save, add).isDisabled())
  await libraryTab(add, en.settings)
  await click(en.thumbnail, add)
  assert.equal(await add.getByLabel(en.jpegQuality).inputValue(), '101')
  await add.getByLabel(en.jpegQuality).fill('80')
  assert.equal(await role('tab', en.settings, add).getAttribute('aria-invalid'), 'false')
  await toggleThumbnailFilters(add, true, false)
  await img('thumbnail-filters')
  for (const label of [en.rows, en.cols]) {
    const dimension = role('combobox', label, add)
    assert.equal(await dimension.innerText(), '3')
    await dimension.click()
    await role('option', '1').click()
  }
  for (const [label, val] of [
    [en.maxEdge, '163'],
    [en.startOffset, '0.125'],
    [en.endOffset, '2'],
    [en.jpegQuality, '76'],
  ])
    await add.getByLabel(label).fill(val)
  await click(en.thumbnail, add)
  const ignored = ['*.sample.*', '**/Extras/']
  await role('textbox', en['lib.ignorePatterns'], add).fill(ignored.join('\n'))
  await click(en['lib.ignorePatterns'], add)
  await checkCollapsedSettings(add)
  await libraryTab(add, en['lib.sources'])
  const cover = execFileSync('ffmpeg', [
    '-nostdin',
    '-loglevel',
    'error',
    '-i',
    clip,
    '-frames:v',
    '1',
    '-f',
    'image2pipe',
    '-vcodec',
    'png',
    '-threads',
    '1',
    '-',
  ])
  await add
    .locator('input[type=file]')
    .setInputFiles({ name: 'cover.png', mimeType: 'image/png', buffer: cover })
  await role('button', en['lib.replace'], add).waitFor()
  assert.equal(await dialogHeight(add), emptyHeight)
  await pickFolder(add, mounts[0], 'Home')
  await pickFolder(add, mounts[1], 'Travel', false)
  assert.equal(await dialogHeight(add), emptyHeight)
  const localPrefix =
    process.platform === 'win32' ? 'file:///' + roots[0].replaceAll('\\', '/') : 'file:///D:/Videos'
  if (process.platform === 'win32') {
    assert.equal(await add.getByLabel(en.prefix).first().inputValue(), '')
    await click(en['lib.useLocalPath'], add)
    assert.equal(decodeURIComponent(await add.getByLabel(en.prefix).first().inputValue()), localPrefix)
  } else {
    await add.getByLabel(en.prefix).first().fill(localPrefix)
  }
  const filePrefix = await add.getByLabel(en.prefix).first().inputValue()
  await add.getByText(filePrefix + '/clips/A%20%231%25.mkv').waitFor()
  await add.getByLabel(en.prefix).nth(1).fill('ftp://nas/path to/travel')
  await add.getByText('ftp://nas/path%20to/travel/clips/A%20%231%25.mkv').waitFor()
  const dialogBody = role('tabpanel', en['lib.sources'], add)
  const headerPositions = () =>
    add.locator('header h2, header button').evaluateAll((items) =>
      items.map((item) => {
        const { x, y, width, height } = item.getBoundingClientRect()
        return item.contains(document.elementFromPoint(x + width / 2, y + height / 2)) ? [x, y] : null
      }),
    )
  const savedScroll = await dialogBody.evaluate((body) => body.scrollTop)
  await dialogBody.evaluate((body) => body.scrollTo(0, 0))
  const atTop = await headerPositions()
  assert.equal(atTop.length, 2)
  assert.ok(atTop.every(Boolean))
  await dialogBody.evaluate((body) => body.scrollTo(0, body.scrollHeight))
  assert.ok(await dialogBody.evaluate((body) => body.scrollTop > 0))
  assert.deepEqual(await headerPositions(), atTop)
  await img('library-editor')
  await dialogBody.evaluate((body, top) => body.scrollTo(0, top), savedScroll)
  await switchWhileEditing(add, en, zh)
  const localized = role('dialog', zh['lib.add'])
  await localized.getByLabel(zh['lib.name']).waitFor()
  assert.equal(await localized.getByLabel(zh['lib.name']).inputValue(), 'Movies')
  assert.equal(await localized.getByLabel(zh['lib.folderName']).count(), 2)
  assert.equal(await role('switch', zh['lib.includeSubfolders'], localized).nth(1).isChecked(), false)
  assert.equal(await localized.getByLabel(zh.prefix).nth(1).inputValue(), 'ftp://nas/path to/travel')
  await role('button', zh['lib.replace'], localized).waitFor()
  await img('cn-library-editor')
  await libraryTab(localized, zh.settings)
  await checkCollapsedSettings(localized, zh)
  await click(zh['lib.ignorePatterns'], localized)
  assert.equal(await role('textbox', zh['lib.ignorePatterns'], localized).inputValue(), ignored.join('\n'))
  await click(zh['lib.ignorePatterns'], localized)
  await click(zh.thumbnail, localized)
  assert.equal(await localized.getByLabel(zh.jpegQuality).inputValue(), '76')
  await click(zh.thumbnail, localized)
  await switchWhileEditing(localized, zh, en)
  await checkCollapsedSettings(add)
  await saveLibrary(add)
  const [movies] = await api('/libraries')
  assert.equal(movies.folder_count, 2)
  assert.equal(movies.thumbnail_mode, 'manual')
  assert.deepEqual(movies.ignore_patterns, ignored)
  assert.equal(movies.thumbnail_settings.jpeg_quality, 76)
  assert.equal(movies.thumbnail_settings.format, 'jpeg')
  assert.equal(movies.thumbnail_settings.filter_black_frames, false)
  assert.equal(movies.thumbnail_settings.deduplicate_similar, true)
  assert.ok(movies.cover_url)
  const trips = await api('/libraries', {
    name: 'Trips',
    folders: [
      {
        mount_id: mounted.find((mount) => mount.path === mounts[1]).id,
        relative_path: 'Empty',
        name: 'Empty',
        enabled: true,
        external_playback_prefix: 'smb://nas/vacations',
      },
    ],
  })
  const unsorted = await api('/libraries', { name: 'Unsorted', folders: [] })
  assert.equal(unsorted.thumbnail_settings.filter_black_frames, true)
  assert.equal(unsorted.thumbnail_settings.deduplicate_similar, false)
  const folders = await api('/roots')
  const [home, travel, empty] = roots.map((path) => folders.find((folder) => folder.mount_path === path))
  assert.equal(home.library_id, movies.id)
  assert.equal(home.external_playback_prefix, filePrefix)
  assert.equal(travel.library_id, movies.id)
  assert.equal(empty.library_id, trips.id)
  assert.equal(home.include_subfolders, true)
  assert.equal(travel.include_subfolders, false)
  assert.equal(empty.include_subfolders, true)
  mkdirSync(join(roots[1], 'nested'))
  copyFileSync(clip, join(roots[1], 'nested', 'Excluded' + suffix))
  for (const path of ['.hidden', 'season/Extras']) {
    mkdirSync(join(roots[0], path), { recursive: true })
    copyFileSync(clip, join(roots[0], path, 'Skipped' + suffix))
  }
  copyFileSync(clip, join(roots[0], '.hidden' + suffix))
  copyFileSync(clip, join(roots[1], 'Trailer.sample' + suffix))
  assert.ok(folders.every((folder) => !folder.scan))
  assert.equal((await api('/videos')).total, 0)
  await page.reload()
  await page.getByText(unsorted.name, { exact: true }).waitFor()
  await img('roots')
  await nav(en.tasks)
  await page.getByText(idleQueue).waitFor()
  const cancelAll = role('button', en.cancelAllJobs)
  const cancelDialog = role('dialog', en.cancelAllJobs)
  assert.equal(await cancelAll.count(), 0)
  assert.equal(await clearButton.count(), 0)
  await click(en.pause)
  await role('button', en.resume).waitFor()
  await api('/scan-runs', {})
  await cancelAll.waitFor()
  assert.equal(await clearButton.count(), 0)
  await cancelAll.click()
  await cancelDialog.getByText(en.cancelAllJobsHint).waitFor()
  await click(en.cancel, cancelDialog)
  await cancelDialog.waitFor({ state: 'hidden' })
  assert.equal((await api('/jobs?status=queued')).total, folders.length)
  await cancelAll.click()
  await click(en.cancelAllJobs, cancelDialog)
  await cancelDialog.waitFor({ state: 'hidden' })
  await page.getByText(idleQueue).waitFor()
  assert.equal(await cancelAll.count(), 0)
  assert.equal((await api('/jobs?status=cancelled')).total, folders.length)
  await clearButton.waitFor()
  await role('combobox', en.status).click()
  await role('option', en.queued).click()
  await page.getByText(en.noJobs).waitFor()
  await clearJobs()
  await click(en.resume)
  await role('button', en.pause).waitFor()
  await nav(en.libraries)
  await click(en['lib.scanAll'])
  await page.waitForURL('**/tasks?tab=scans')
  await waitForTasks()
  assert.equal((await api('/summary')).ready, 18)
  const localVideo = (await api('/videos?root=' + home.id)).items[0]
  const start = await api('/videos/' + localVideo.id + '/external-start?start_ms=1234')
  assert.equal(start.external_playback_prefix, filePrefix)
  assert.equal(start.start_ms, 1234)
  assert.equal(start.relative_path, localVideo.relative_path)
  assert.equal((await api('/videos?q=Excluded')).total, 0)
  assert.equal((await api('/jobs?type=thumbnail')).total, 0)
  assert.ok((await api('/videos')).items.every((video) => !video.thumbnail_url))
  await img('scans')
  await require('./checkOrganize.cjs')(page, base, en, api)
  await nav(en.home)
  const sort = role('combobox', en.sort)
  const checkSort = async (key, order, lang = en) => {
    await role('combobox', lang.sort).getByText(lang[key], { exact: true }).waitFor()
    const arrow = order === 'desc' ? '.lucide-arrow-down-wide-narrow' : '.lucide-arrow-up-narrow-wide'
    await role('button', lang[order]).locator(arrow).waitFor()
    const { items } = await api('/videos?sort=' + key + '&order=' + order)
    await page.waitForFunction(
      (links) => {
        const cards = [...document.querySelectorAll('.open-video')]
        return cards.length > 1 && cards.every((card, i) => card.getAttribute('href') === links[i])
      },
      items.map((video) => '/videos/' + video.id),
    )
  }
  let order = 'desc'
  await checkSort('added', order)
  const resolutionFilter = role('button', en['filter.resolution'])
  const band = (value) => role('menuitemcheckbox', en['filter.resolution.' + value])
  const resolutionParam = () => new URL(page.url()).searchParams.get('resolution')
  await resolutionFilter.click()
  await band('1080').waitFor()
  const bands = ['2160', '1440', '1080', '720', '480', 'below480', 'unknown']
  assert.deepEqual(
    await page.getByRole('menuitemcheckbox').allTextContents(),
    bands.map((value) => en['filter.resolution.' + value]),
  )
  await band('1080').click()
  await page.getByText(en.noneFound, { exact: true }).waitFor()
  assert.equal(await band('1080').getAttribute('aria-checked'), 'true')
  // The test clips are 320 × 180. Adding their band restores them without closing the menu.
  await band('below480').click()
  await total(18)
  await page.keyboard.press('Escape')
  assert.equal(resolutionParam(), '1080,below480')
  await page.reload()
  await total(18)
  assert.equal(await resolutionFilter.getAttribute('aria-pressed'), 'true')
  assert.equal(await resolutionFilter.textContent(), '2')
  await resolutionFilter.click()
  await band('below480').click()
  await page.getByText(en.noneFound, { exact: true }).waitFor()
  await role('menuitem', en['filter.reset']).click()
  await total(18)
  assert.equal(resolutionParam(), null)
  assert.equal(await resolutionFilter.getAttribute('aria-pressed'), 'false')
  const cardSize = role('combobox', en.cardSize)
  assert.equal(await sort.locator(':scope > svg:first-child').count(), 0)
  await cardSize.locator(':scope > svg.lucide-scaling:first-child').waitFor()
  const chooseSize = async (size) => {
    await cardSize.click()
    await role('option', en['cardSize.' + size]).click()
    await cardSize.getByText(en['cardSize.' + size], { exact: true }).waitFor()
  }
  const checkColumns = (count) =>
    page.waitForFunction((n) => document.querySelector('.video-row')?.childElementCount === n, count)
  await cardSize.getByText(en['cardSize.medium']).waitFor()
  await checkColumns(4)
  // Toggling the sidebar changes the column count at this viewport.
  // Reopening it should return to the same video and scroll offset.
  const normalSize = page.viewportSize()
  await page.setViewportSize({ width: 1270, height: 740 })
  await checkColumns(3)
  const gridScroll = page.locator('.results')
  await gridScroll.evaluate((el) => (el.scrollTop = 511))
  await click(en.collapseSidebar)
  await page.waitForFunction(sidebarFits, 72)
  await checkColumns(4)
  await click(en.expandSidebar)
  await page.waitForFunction(sidebarFits, 218)
  await checkColumns(3)
  await page.waitForFunction(() => document.querySelector('.results').scrollTop === 511)
  await gridScroll.evaluate((el) => (el.scrollTop = 0))
  await page.setViewportSize(normalSize)
  await checkColumns(4)
  for (const [size, columns] of [
    ['larger', 2],
    ['large', 3],
    ['medium', 4],
    ['small', 5],
    ['smaller', 6],
  ]) {
    await chooseSize(size)
    await checkColumns(columns)
  }
  await click(en.list)
  await cardSize.waitFor({ state: 'hidden' })
  await checkColumns(1)
  await click(en.grid)
  await page.reload()
  await cardSize.getByText(en['cardSize.smaller']).waitFor()
  await checkColumns(6)
  await page.setViewportSize({ width: 750, height: 830 })
  await cardSize.waitFor({ state: 'hidden' })
  await checkColumns(2)
  await page.setViewportSize({ width: 800, height: 830 })
  await cardSize.getByText(en['cardSize.smaller']).waitFor()
  await checkColumns(4)
  await chooseSize('large')
  await checkColumns(1)
  const cardWidth = () =>
    page
      .locator('.video-item')
      .first()
      .evaluate((el) => el.clientWidth)
  const largeWidth = await cardWidth()
  await chooseSize('larger')
  assert.ok((await cardWidth()) > largeWidth)
  await page.setViewportSize({ width: 1366, height: 830 })
  await chooseSize('medium')
  await checkColumns(4)
  const checkCardTitle = async () => {
    const title = page.locator('.video-item .caption h3').first()
    await title.hover()
    const hits = await title.evaluate((el) => {
      const card = el.closest('.video-item')
      const link = card.querySelector('.open-video')
      const atCenter = (node) => {
        const { left, top, width, height } = node.getBoundingClientRect()
        return document.elementFromPoint(left + width / 2, top + height / 2)
      }
      const caption = card.querySelector('.caption').getBoundingClientRect()
      const rect = el.getBoundingClientRect()
      const outside = [atCenter(card.querySelector('.poster'))]
      const path = card.querySelector('.compact-path')
      if (!path) outside.push(atCenter(card.querySelector('.meta')))
      if (caption.right - rect.right > 4)
        outside.push(document.elementFromPoint(caption.right - 2, rect.top + rect.height / 2))
      return {
        title: atCenter(el) === el && el.title === el.textContent && el.closest('a') === link,
        path: !path || (!!path.title && atCenter(path)?.closest('a') === link),
        card: outside.every((target) => target === link && !target.closest('[title]')),
      }
    })
    assert.deepEqual(hits, { title: true, path: true, card: true })
  }
  await checkCardTitle()
  const markedOnly = role('button', en['filter.marked'])
  assert.equal(await markedOnly.getAttribute('aria-pressed'), 'false')
  await resolutionFilter.click()
  await band('below480').click()
  await page.keyboard.press('Escape')
  await markedOnly.click()
  await page.getByText(en.noneFound, { exact: true }).waitFor()
  await click(en.clearFilters, page.locator('.empty'))
  await total(18)
  assert.equal(await markedOnly.getAttribute('aria-pressed'), 'false')
  assert.equal(resolutionParam(), null)
  for (const key of ['created', 'modified', 'added']) {
    await sort.click()
    await role('option', en[key]).click()
    await page.waitForURL((url) => url.searchParams.get('sort') === key)
    await checkSort(key, order)
    await click(en[order])
    order = order === 'desc' ? 'asc' : 'desc'
    await checkSort(key, order)
  }
  await sort.click()
  await role('option', en.name).click()
  await checkSort('name', 'asc')
  await page.locator('.video-item').first().hover()
  assert.equal(await role('button', en.previewThumbnail).count(), 0)
  await page.locator('.open-video').first().click()
  await click(en.more)
  assert.ok(await role('menuitem', en.viewThumbnail).isDisabled())
  await page.keyboard.press('Escape')
  await role('menuitem', en.viewThumbnail).waitFor({ state: 'hidden' })
  const [first, second] = (await api('/videos')).items
  const shared = 'Hiking'
  const renamed = 'Hiking trails'
  const selected = ['Autumn', 'Forest', 'Nature', 'Sunset', 'Travel']
  const views = ['Alpine', 'Coastal', 'Mountain', 'Ocean', 'River', 'Valley'].map((name) => name + ' views')
  const candidates = ['Aerial', 'Beach', 'City', 'Harbor', 'Lake', ...views]
  const setTags = (video, tags) => api('/videos/' + video.id, { tags }, 'PATCH')
  const checkTags = async (...common) => {
    for (const [video, own] of [
      [first, selected],
      [second, candidates],
    ]) {
      const updated = await api('/videos/' + video.id)
      assert.deepEqual(updated.tags, [...own, ...common].sort())
    }
  }
  await setTags(first, [...selected, shared])
  await setTags(second, [...candidates, shared])
  const checkTagLink = async (name, query) => {
    const previous = page.url()
    await role('link', name).click()
    await page.waitForURL(
      (url) =>
        url.pathname === '/' &&
        url.searchParams.get('q') === query &&
        url.searchParams.get('fields') === 'tags',
    )
    await total(2)
    await page.goBack()
    await page.waitForURL(previous)
  }
  await page.goto(base + '/?q=' + shared + '&fields=tags')
  const cardTags = page.locator(`.open-video[href="/videos/${first.id}"] .meta .truncate`)
  await cardTags.hover()
  assert.ok(await cardTags.evaluate((el) => el.scrollWidth > el.clientWidth))
  assert.equal(await cardTags.getAttribute('title'), [...selected, shared].sort().join(' · '))
  await cardTags.click()
  await page.waitForURL(base + '/videos/' + first.id)
  await checkTagLink(shared, shared)
  await videoAction(en.editVideo)
  const editor = role('dialog', en.editVideo)
  const suggestions = editor.locator('button.ghost.small')
  await suggestions.nth(4).waitFor()
  assert.equal(await suggestions.count(), 5)
  assert.deepEqual(await suggestions.allTextContents(), [...candidates].sort().slice(0, 5))
  assert.deepEqual(await editor.locator('button.chip').allTextContents(), [...selected, shared].sort())
  const saveButton = role('button', en.save, editor)
  await saveButton.click({ trial: true })
  const editorLayout = () => Promise.all([dialogHeight(editor), saveButton.boundingBox()])
  const initialLayout = await editorLayout()
  const tagInput = editor.getByLabel(en.tags)
  await tagInput.fill('No matching tag')
  await suggestions.first().waitFor({ state: 'detached' })
  assert.deepEqual(await editorLayout(), initialLayout)
  await tagInput.fill('views')
  await suggestions.filter({ hasText: 'views' }).nth(4).waitFor()
  assert.equal(await suggestions.count(), 5)
  await img('tag-suggestions')
  await suggestions.getByText('Alpine views').click()
  const selectedTag = editor.locator('button.chip').filter({ hasText: 'Alpine views' })
  await selectedTag.waitFor()
  await suggestions.getByText('Harbor').waitFor()
  assert.equal(await suggestions.count(), 5)
  assert.ok(!(await suggestions.allTextContents()).includes('Alpine views'))
  assert.deepEqual(await editorLayout(), initialLayout)
  await selectedTag.click()
  await suggestions.getByText('Alpine views').waitFor()
  assert.deepEqual(await editorLayout(), initialLayout)
  for (let i = 1; i <= 12; i++) {
    await tagInput.fill('Mountain landscapes and hiking routes ' + i)
    await tagInput.press('Enter')
  }
  await suggestions.nth(4).waitFor()
  const scrollArea = editor.locator('.dialog-body')
  await scrollArea.evaluate((body) => body.scrollTo(0, body.scrollHeight))
  assert.ok(await scrollArea.evaluate((body) => body.scrollTop > 0))
  assert.deepEqual(await editorLayout(), initialLayout)
  const lastSuggestion = await suggestions.last().boundingBox()
  assert.ok(
    lastSuggestion.y + lastSuggestion.height <= (await editor.locator('.editor-footer').boundingBox()).y,
  )
  await img('editor-overflow')
  await click(en.cancel, editor)
  await editor.waitFor({ state: 'hidden' })
  await nav(en.tags)
  await heading(en.tags).waitFor()
  assert.equal(page.url(), base + '/tags')
  const records = page.locator('article.tag-record')
  await records.getByText(shared, { exact: true }).waitFor()
  await img('tags')
  await page.getByLabel(en.searchTags).fill('hiking')
  await records.getByText('Aerial', { exact: true }).waitFor({ state: 'hidden' })
  await records.getByText(shared, { exact: true }).waitFor()
  assert.equal(await records.count(), 1)
  await records.getByText(en['total.other'].replace('{count}', '2'), { exact: true }).waitFor()
  await click(en.renameTagNamed.replace('{name}', shared))
  const rename = role('dialog', en.renameTag)
  await rename.getByLabel(en.tagName).fill(renamed)
  await click(en.save, rename)
  await rename.waitFor({ state: 'hidden' })
  await checkTags(renamed)
  await checkTagLink(renamed, `"${renamed}"`)
  const removeTag = role('dialog', en.deleteTag)
  const deleteTag = en.deleteTagNamed.replace('{name}', renamed)
  await click(deleteTag)
  await removeTag.getByText(en.deleteTagHint.replace('{name}', renamed)).waitFor()
  await click(en.cancel, removeTag)
  await removeTag.waitFor({ state: 'hidden' })
  await checkTags(renamed)
  await click(deleteTag)
  await click(en.delete, removeTag)
  await removeTag.waitFor({ state: 'hidden' })
  await page.getByText(en.noMatchingTags).waitFor()
  await checkTags()
  await setTags(first, first.tags)
  await setTags(second, second.tags)
  await nav(en.libraries)
  await click(en['lib.generate'])
  await page.waitForURL('**/tasks?tab=queue&type=thumbnail')
  await waitForTasks()
  assert.equal((await api('/jobs?type=thumbnail')).total, 18)
  assert.ok((await api('/videos')).items.every((video) => video.thumbnail_url))
  await nav(en.libraries)
  await click(en['lib.menu'].replace('{name}', movies.name))
  await role('menuitem', en['lib.generate']).click()
  await page.getByText(en['lib.noThumbnailsNeeded']).waitFor()
  const clearThumbs = await openLibrary(movies, en['lib.clearThumbnails'])
  assert.ok((await api('/videos')).items.every((video) => video.thumbnail_url))
  await click(en['lib.clearThumbnails'], clearThumbs)
  await clearThumbs.waitFor({ state: 'hidden' })
  assert.ok((await api('/videos')).items.every((video) => !video.thumbnail_url))
  await click(en['lib.menu'].replace('{name}', movies.name))
  await role('menuitem', en['lib.generate']).click()
  await page.waitForURL('**/tasks?tab=queue&type=thumbnail')
  await waitForTasks()
  await clearJobs()
  assert.ok((await api('/videos')).items.every((video) => video.thumbnail_url))
  await require('./checkDuplicates.cjs')(page, base, en)
  await require('./checkCollections.cjs')(page, base, en, api)
  await require('./checkBulkEdit.cjs')(page, base, en, api)
  const scopeBar = page.locator('.scope-pickers')
  const scopeTrigger = role('button', en['filter.scope'], scopeBar)
  for (const library of [movies, unsorted]) {
    await nav(en.libraries)
    if (library.id === movies.id) {
      await page
        .locator('.lib-card-link')
        .filter({ hasText: en['total.other'].replace('{count}', '18') })
        .waitFor()
      await img('libraries')
    }
    await page.locator('.lib-card-link').filter({ hasText: library.name }).click()
    await page.waitForURL('**/?library=' + library.id)
    scope([library], [])
    if (library.id === unsorted.id) await page.getByText(en['filter.emptyScope']).waitFor()
    else await total(18)
    assert.equal(await scopeTrigger.innerText(), library.name)
  }
  for (const [library, folder] of [
    [movies, home],
    [trips, empty],
  ]) {
    await nav(en.libraries)
    const editor = await openLibrary(library)
    await role('link', en.view, editor.locator('.lib-folder').filter({ hasText: folder.mount_path })).click()
    await page.waitForURL('**/?root=' + folder.id)
    scope([], [folder])
    if (folder.id === empty.id) await page.getByText(en['filter.emptyScope']).waitFor()
    else await total(9)
    assert.equal(await scopeTrigger.innerText(), folder.name)
  }
  await click(en.clearFilters, page.locator('.empty'))
  await total(18)
  const checkThumbnailPreview = async (src, width = 0) => {
    const preview = page.getByRole('dialog').locator('img.thumbnail-preview')
    await preview.waitFor()
    await preview.evaluate((el) => el.decode())
    assert.equal(await preview.evaluate((el) => el.currentSrc), src)
    assert.ok(
      await preview.evaluate(
        (el, original) =>
          el.clientWidth > original && el.clientHeight < innerHeight && el.clientWidth < innerWidth,
        width,
      ),
    )
  }
  const previewThumbnail = async (lang) => {
    const url = page.url()
    const card = page.locator('.video-item:has(.poster img)').first()
    assert.equal(await card.locator('.poster img').evaluate((el) => getComputedStyle(el).objectFit), 'cover')
    const button = role('button', lang.previewThumbnail, card)
    await page.mouse.move(0, 0)
    const trigger = await button.elementHandle()
    await page.waitForFunction((el) => getComputedStyle(el).opacity === '0', trigger)
    await card.hover()
    await page.waitForFunction((el) => getComputedStyle(el).opacity === '1', trigger)
    if (lang === en) await img('thumbnail-hover')
    const [src, width] = await card.locator('.poster img').evaluate((el) => [el.currentSrc, el.clientWidth])
    await button.click()
    await checkThumbnailPreview(src, width)
    assert.equal(page.url(), url)
  }
  await previewThumbnail(en)
  await page.keyboard.press('Escape')
  await page.getByRole('dialog').waitFor({ state: 'hidden' })
  // A thumbnail record can outlive the image file.
  const missingImage = await context.newPage()
  try {
    await missingImage.route('**/api/videos/*/thumbnail?*', (route) => route.fulfill({ status: 404 }))
    await missingImage.goto(base)
    const card = missingImage.locator('.video-item').first()
    await card.locator('.poster > svg').waitFor()
    assert.equal(await role('button', en.previewThumbnail, card).count(), 0)
    await card.locator('.open-video').click()
    await click(en.more, missingImage)
    assert.ok(await role('menuitem', en.viewThumbnail, missingImage).isDisabled())
  } finally {
    await missingImage.close()
    await page.bringToFront()
  }
  const clearScope = role('button', en['filter.clearScope'], scopeBar)
  const scopeDialog = role('dialog', en['filter.scope'])
  const openScope = () => scopeTrigger.click()
  const selectScope = (item) => role('checkbox', item.name, scopeDialog)
  const applyScope = async () => {
    await click(en['filter.apply'], scopeDialog)
    await scopeDialog.waitFor({ state: 'hidden' })
  }
  const unfiltered = page.url()
  await openScope()
  await scopeDialog.waitFor()
  const triggerBox = await scopeTrigger.boundingBox()
  assert.ok((await scopeDialog.boundingBox()).y >= triggerBox.y + triggerBox.height)
  await click(movies.name, scopeDialog)
  assert.equal(await selectScope(movies).isChecked(), false)
  assert.equal(await selectScope(empty).count(), 0)
  await role('textbox', en['filter.scopeSearch'], scopeDialog).fill(empty.mount_path)
  await selectScope(empty).waitFor()
  assert.equal(await selectScope(home).count(), 0)
  assert.ok(!(await scopeDialog.innerText()).includes(empty.mount_path))
  assert.equal(await selectScope(empty).getAttribute('title'), empty.name)
  await selectScope(empty).click()
  assert.equal(page.url(), unfiltered)
  await applyScope()
  scope([], [empty])
  await page.getByText(en['filter.emptyScope']).waitFor()

  await openScope()
  await click(en['filter.reset'], scopeDialog)
  assert.equal(await selectScope(empty).isChecked(), false)
  scope([], [empty])
  await page.keyboard.press('Escape')
  await scopeDialog.waitFor({ state: 'hidden' })
  await openScope()
  assert.ok(await selectScope(empty).isChecked())
  await click(en['filter.reset'], scopeDialog)
  await selectScope(trips).click()
  await selectScope(home).click()
  assert.equal(await selectScope(movies).getAttribute('aria-checked'), 'mixed')
  assert.ok(await selectScope(empty).isChecked())
  await img('multi')
  scope([], [empty])
  await applyScope()
  scope([trips], [home])
  await total(9)
  assert.equal(await scopeTrigger.innerText(), '1 library · 1 folder')
  assert.equal(await scopeTrigger.getAttribute('aria-pressed'), 'true')
  assert.equal(await page.locator('.scope-chips').count(), 0)
  await openScope()
  await click(en['filter.reset'], scopeDialog)
  await page.mouse.click(2, 2)
  await scopeDialog.waitFor({ state: 'hidden' })
  scope([trips], [home])
  await openScope()
  assert.ok(await selectScope(home).isChecked())
  await click(en['filter.reset'], scopeDialog)
  await applyScope()
  scope([], [])
  await total(18)
  assert.equal(await scopeTrigger.innerText(), en['filter.library.all'])
  assert.equal(await scopeTrigger.getAttribute('aria-pressed'), 'false')
  await openScope()
  await selectScope(movies).click()
  assert.ok(await selectScope(home).isChecked())
  assert.ok(await selectScope(travel).isChecked())
  await selectScope(empty).click()
  await applyScope()
  scope([movies], [empty])
  await total(18)
  await click(en.list)
  const firstRow = page.locator('.list-item').first()
  const zoom = role('button', en.previewThumbnail, firstRow)
  await zoom.waitFor({ state: 'attached' })
  await checkCardTitle()
  await firstRow.locator('.open-video').focus()
  await page.keyboard.press('Tab')
  assert.ok(await zoom.evaluate((el) => el === document.activeElement))
  await page.keyboard.press('Enter')
  await page.getByRole('dialog').locator('img').waitFor()
  await page.locator('.backdrop').click({ position: { x: 10, y: 10 } })
  await page.getByRole('dialog').waitFor({ state: 'hidden' })
  assert.equal(await firstRow.evaluate((el) => el.offsetHeight), 56)
  await page.locator('.results').evaluate((e) => (e.scrollTop = 300))
  await delay(150)
  const item = page.locator('.open-video').nth(4)
  await item.click()
  await page.waitForURL('**/videos/*')
  await img('detail')
  const playerFit = () => page.locator('video').evaluate((el) => getComputedStyle(el).objectFit)
  assert.equal(await playerFit(), 'cover')
  const original = await api(new URL(page.url()).pathname)
  const dialog = page.getByRole('dialog')
  for (const label of [en.more, en.openExternal]) {
    const button = role('button', label, page.locator('.detail .heading'))
    assert.equal(await button.getAttribute('aria-label'), label)
    assert.equal(await button.getAttribute('title'), label)
    assert.equal(await button.innerText(), '')
    assert.equal(await button.locator('svg').count(), 1)
  }
  const checkExternalMenu = async (lang, marker) => {
    await click(marker ? lang.openExternal + ' · ' + marker : lang.openExternal)
    await role('menuitem', lang.trouble).waitFor()
    const actions = marker ? [lang.fromMarker, lang.http] : [lang.current, lang.fromStart, lang.http]
    assert.deepEqual(await page.getByRole('menuitem').allInnerTexts(), [
      ...[lang.mpv, lang.vlc].flatMap((player) => actions.map((action) => player + ' · ' + action)),
      lang.trouble,
    ])
  }
  await checkExternalMenu(en)
  await role('menuitem', en.trouble).click()
  await checkLauncherHelp(en)
  await videoAction(en.viewThumbnail)
  await checkThumbnailPreview(new URL(original.thumbnail_url, base).href)
  await click(en.close, dialog)
  await dialog.waitFor({ state: 'hidden' })
  const probeCount = async () => (await api('/jobs?type=probe')).total
  const beforeProbe = await probeCount()
  const confirmProbe = role('dialog', en.regenerate)
  await videoAction(en.regenerate)
  await confirmProbe.getByText(en.reprobeHint.replace('{title}', original.title)).waitFor()
  await img('confirm-reprobe')
  await click(en.cancel, confirmProbe)
  await confirmProbe.waitFor({ state: 'hidden' })
  assert.equal(await probeCount(), beforeProbe)
  await videoAction(en.regenerate)
  await click(en.regenerate, confirmProbe)
  await confirmProbe.waitFor({ state: 'hidden' })
  await waitForTasks()
  assert.equal(await probeCount(), beforeProbe + 1)
  assert.equal((await api('/videos/' + original.id)).thumbnail_url, original.thumbnail_url)
  await click(en.refresh)
  await videoAction(en.generateThumbnail)
  assert.equal(await dialog.getByLabel(en.jpegQuality).inputValue(), '76')
  assert.equal(await thumbnailMode(dialog).count(), 0)
  assert.equal(await dialog.getByLabel(en.startOffset).inputValue(), '0.125')
  await toggleThumbnailFilters(dialog, false, true)
  await role('combobox', en.format, dialog).click()
  await role('option', en['format.webp']).click()
  assert.equal(await dialog.getByLabel(en.jpegQuality).count(), 0)
  await img('generate-thumbnail')
  const request = page.waitForRequest(
    (req) => req.method() === 'POST' && req.url() === base + '/api/videos/' + original.id + '/thumbnail',
  )
  await click(en.generateThumbnail, dialog)
  const payload = (await request).postDataJSON()
  assert.ok(!('thumbnail_mode' in payload))
  const temporarySettings = payload.settings
  assert.ok(!('thumbnail_mode' in temporarySettings))
  assert.equal(temporarySettings.filter_black_frames, true)
  assert.equal(temporarySettings.deduplicate_similar, false)
  await dialog.waitFor({ state: 'hidden' })
  await waitForTasks()
  const generated = await api('/videos/' + original.id)
  assert.notEqual(original.thumbnail_url, generated.thumbnail_url)
  assert.equal((await fetch(base + generated.thumbnail_url)).headers.get('content-type'), 'image/webp')
  assert.deepEqual((await api('/libraries/' + movies.id)).thumbnail_settings, movies.thumbnail_settings)
  const picker = page.waitForEvent('filechooser')
  await videoAction(en.uploadThumbnail)
  await (await picker).setFiles({ name: 'picture.png', mimeType: 'image/png', buffer: cover })
  await page.getByText(en.thumbnailUploaded).waitFor()
  const uploaded = await api('/videos/' + original.id)
  assert.deepEqual(Buffer.from(await (await fetch(base + uploaded.thumbnail_url)).arrayBuffer()), cover)
  await videoAction(en.viewThumbnail)
  await checkThumbnailPreview(new URL(uploaded.thumbnail_url, base).href)
  await click(en.close, dialog)
  await dialog.waitFor({ state: 'hidden' })
  await videoAction(en.editVideo)
  await dialog.getByLabel(en.title).fill(zh.markers)
  await dialog.getByLabel(en.tags).fill(zh.title)
  await dialog.getByLabel(en.tags).press('Enter')
  // Keep a tag matching the marker so the video stays visible when marker search is off.
  await dialog.getByLabel(en.tags).fill(zh.name)
  await click(en.save, dialog)
  await dialog.waitFor({ state: 'hidden' })
  await click(en.like)
  const addMarker = () => click(en.addMarker, page.locator('.marker-panel'))
  const generateMarkerImage = role('switch', en.generateThumbnail, dialog)
  await addMarker()
  assert.equal(await dialog.getByLabel(en.name).inputValue(), 'Marker 1')
  assert.equal(await generateMarkerImage.isChecked(), false)
  await generateMarkerImage.click()
  await dialog.getByLabel(en.name).fill(zh.name)
  await dialog.getByLabel(en.markerTime).fill('00:03.250')
  await click(en.save, dialog)
  await dialog.waitFor({ state: 'hidden' })
  await waitForTasks()
  const markerImage = page.locator('.jump .marker-thumbnail img')
  await markerImage.evaluate((el) => el.decode())
  assert.deepEqual(
    await markerImage.evaluate((el) => [
      getComputedStyle(el).objectFit,
      getComputedStyle(el.parentElement).borderRadius,
    ]),
    ['cover', '2px'],
  )
  const markerURL = await markerImage.evaluate((el) => el.currentSrc)
  assert.equal((await fetch(markerURL)).headers.get('content-type'), 'image/jpeg')
  const longEdge = await markerImage.evaluate((el) => Math.max(el.naturalWidth, el.naturalHeight))
  assert.ok(longEdge > 0 && longEdge <= 160)
  assert.equal((await api('/jobs?type=marker_thumbnail')).total, 1)
  assert.equal((await api('/videos/' + original.id)).thumbnail_url, uploaded.thumbnail_url)
  const tick = page.locator('.vh-tick')
  const isMuted = (tab) => tab.locator('video').evaluate((video) => video.muted)
  await tick.waitFor({ state: 'attached' })
  assert.equal(await isMuted(page), false)
  const settingsTab = await context.newPage()
  const togglePlaybackSettings = async () => {
    await settingsTab.goto(base + '/settings')
    await role('switch', en.showTimelineMarkers, settingsTab).click()
    await role('switch', en.generateMarkerThumbnails, settingsTab).click()
    await role('switch', en.defaultMuted, settingsTab).click()
    await click(en.saveSettings, settingsTab)
    await settingsTab.getByText(en.saved, { exact: true }).waitFor()
  }
  try {
    await addMarker()
    assert.equal(await dialog.getByLabel(en.name).inputValue(), 'Marker 2')
    assert.equal(await generateMarkerImage.isChecked(), false)
    await dialog.getByLabel(en.markerTime).fill('00:06.250')
    await togglePlaybackSettings()
    await tick.waitFor({ state: 'detached' })
    assert.equal(await generateMarkerImage.isChecked(), false)
    assert.equal(await isMuted(page), false)
    await settingsTab.goto(page.url())
    await settingsTab.locator('.marker-panel .jump').waitFor()
    assert.equal(await settingsTab.locator('.vh-tick').count(), 0)
    assert.equal(await isMuted(settingsTab), true)
    await click(en['player.unmuting'], settingsTab)
    assert.equal(await isMuted(settingsTab), false)
    await settingsTab.reload()
    assert.equal(await isMuted(settingsTab), true)
    await settingsTab.goto(base + '/tasks?tab=queue&type=marker_thumbnail')
    await settingsTab.locator('.record').getByText(en.marker_thumbnail, { exact: true }).waitFor()
    await page.bringToFront()
    await click(en.save, dialog)
    await dialog.waitFor({ state: 'hidden' })
    const secondMarker = page.locator('.marker').filter({ hasText: 'Marker 2' })
    await secondMarker.locator('.jump .marker-thumbnail svg').waitFor()
    assert.equal((await api('/jobs?type=marker_thumbnail')).total, 1)
    await img('marker-thumbnails')
    await addMarker()
    assert.equal(await generateMarkerImage.isChecked(), true)
    await click(en.cancel, dialog)
    await dialog.waitFor({ state: 'hidden' })
    // A concurrent time edit must survive saving an older rename form.
    await click(en.more + ' · Marker 2', secondMarker)
    await role('menuitem', en.editMarker).click()
    await dialog.getByLabel(en.name).fill('Stale rename')
    const videoPath = '/videos/' + original.id
    const snapshot = await api(videoPath)
    const second = snapshot.markers.find((m) => m.name === 'Marker 2')
    const markerPath = videoPath + '/markers/' + second.id
    await api(
      markerPath,
      { version: snapshot.source_version, revision: second.updated_at, position_ms: 7250 },
      'PATCH',
    )
    await secondMarker.getByText('00:07.250').waitFor()
    await checkConflict(markerPath, en.save, dialog)
    assert.equal((await api(videoPath)).markers.find((m) => m.id === second.id).position_ms, 7250)
    await click(en.cancel, dialog)
    await dialog.waitFor({ state: 'hidden' })
    await click(en.more + ' · Marker 2', secondMarker)
    await role('menuitem', en.deleteMarker).click()
    await click(en.delete, dialog)
    await dialog.waitFor({ state: 'hidden' })
    await secondMarker.waitFor({ state: 'detached' })
    await togglePlaybackSettings()
    await tick.waitFor({ state: 'attached' })
  } finally {
    await settingsTab.close()
    await page.bringToFront()
  }
  await checkExternalMenu(en, zh.name)
  await page.keyboard.press('Escape')
  await role('menuitem', en.trouble).waitFor({ state: 'hidden' })
  await page.locator('.jump').click()
  await page.waitForFunction(
    () => {
      const v = document.querySelector('video')
      return v?.readyState >= 2 && v.paused && Math.abs(v.currentTime - 3.25) < 1
    },
    null,
    { timeout: 20000 },
  )
  const session = (await api('/playback/sessions'))[0]
  assert.equal(await playerFit(), 'contain')
  assert.equal(session.mode, process.env.TEST_HLS ? 'remux' : 'direct')
  const sid = session.id
  await click(en['player.capture'])
  await img('capture')
  await click(en['player.useFrame'], dialog)
  await dialog.waitFor({ state: 'hidden' })
  await waitForTasks()
  assert.notEqual((await api('/videos/' + original.id)).thumbnail_url, uploaded.thumbnail_url)
  assert.equal((await api('/playback/sessions'))[0].id, sid)
  await page.locator('video').evaluate((v) => v.play())
  // Alternate native media controls with the app's own toggle.
  const screen = (action) => page.locator('.vh-screen[aria-label="' + en['player.' + action] + '"]')
  await screen('pause').click()
  await screen('play').click()
  await screen('pause').waitFor()
  await page.locator('video').evaluate((v) => v.pause())
  await screen('play').click()
  await screen('pause').waitFor()
  assert.equal(await page.locator('video').evaluate((v) => v.paused), false)
  await addMarker()
  assert.equal(await generateMarkerImage.isChecked(), false)
  await dialog.getByLabel(en.name).fill('Keep this draft')
  const frozen = await dialog.getByLabel(en.markerTime).inputValue()
  const initial = await page.locator('video').evaluate((v) => v.currentTime)
  await switchWhileEditing(dialog, en, zh)
  await dialog.getByLabel(zh.name).waitFor()
  assert.equal(await dialog.getByLabel(zh.name).inputValue(), 'Keep this draft')
  await page.waitForFunction((start) => document.querySelector('video').currentTime >= start + 1, initial)
  assert.equal(await dialog.getByLabel(zh.markerTime).inputValue(), frozen)
  assert.equal((await api('/playback/sessions'))[0].id, sid)
  await switchWhileEditing(dialog, zh, en)
  await click(en.cancel, dialog)
  await dialog.waitFor({ state: 'hidden' })
  await img('marker')
  await click(en.back)
  await page.locator('.list-item').first().waitFor()
  await delay(300)
  assert.equal(await page.locator('.results').evaluate((e) => e.scrollTop), 300)
  scope([movies], [empty])
  await click(en.grid)
  await page.reload()
  await page.locator('article').first().waitFor()
  scope([movies], [empty])
  await click(en['filter.available'])
  await markedOnly.click()
  await page.locator('.heading').getByText(en['total.one'].replace('{count}', '1'), { exact: true }).waitFor()
  assert.equal(await markedOnly.getAttribute('aria-pressed'), 'true')
  assert.equal(await page.locator('.open-video').getAttribute('href'), '/videos/' + original.id)
  await markedOnly.click()
  await click(en['filter.available'])
  await total(18)
  const searchVideos = async (query) => {
    await page.getByLabel(en.search).fill(query)
    await page.waitForURL((url) => url.searchParams.get('q') === query)
  }
  await searchVideos(`"${zh.markers} ${zh.name}"`)
  await page.getByText(en.noneFound, { exact: true }).waitFor()
  await searchVideos(`${zh.markers} "${zh.name}"`)
  await page.locator(`.hit[href^="/videos/${original.id}?marker="]`).waitFor()
  await searchVideos(zh.name)
  await page.locator('.hit').first().waitFor()
  const searchFields = role('button', en['filter.searchFields'])
  const field = (label) => role('menuitemcheckbox', label)
  const fieldsParam = () => new URL(page.url()).searchParams.get('fields')
  assert.equal(fieldsParam(), null)
  assert.equal(await searchFields.getAttribute('aria-pressed'), 'false')
  await searchFields.click()
  for (const label of [en.title, en.path, en.tags, en.markers])
    assert.equal(await field(label).getAttribute('aria-checked'), 'true')
  await field(en.markers).click()
  await page.locator('.hit').waitFor({ state: 'detached' })
  await page.locator('.video-item .meta').filter({ hasText: zh.name }).waitFor()
  assert.equal(await page.locator('.hit').count(), 0)
  assert.equal(fieldsParam(), 'title,path,tags')
  await img('search-fields')
  await field(en.tags).click()
  await page.getByText(en.noneFound, { exact: true }).waitFor()
  await field(en.path).click()
  await field(en.title).and(page.locator('[aria-disabled="true"]')).waitFor()
  assert.equal(await field(en.title).getAttribute('aria-checked'), 'true')
  assert.equal(fieldsParam(), 'title')
  await page.keyboard.press('Escape')
  assert.equal(await searchFields.getAttribute('aria-pressed'), 'true')
  await searchFields.click()
  await field(en.markers).click()
  await page.locator('.hit').waitFor()
  await field(en.path).click()
  await field(en.path).and(page.locator('[aria-checked="true"]')).waitFor()
  await field(en.tags).click()
  await field(en.tags).and(page.locator('[aria-checked="true"]')).waitFor()
  await page.keyboard.press('Escape')
  assert.equal(await searchFields.getAttribute('aria-pressed'), 'false')
  assert.equal(fieldsParam(), null)
  await click(en.favorite)
  // A match is already visible in the unfiltered view. Wait for React to
  // switch to the favorites query before checking the resulting cards.
  await page.getByRole('button', { name: en.favorite, exact: true, pressed: true }).waitFor()
  await page.locator('.hit').first().waitFor()
  assert.equal(await page.locator('.video-item').count(), 1)
  console.log('scope', page.url())
  await clearScope.click()
  scope([], [])
  assert.equal(new URL(page.url()).searchParams.get('favorite'), '1')
  assert.equal(new URL(page.url()).searchParams.get('q'), zh.name)
  for (const query of ['root=987656', 'library=987656']) {
    await page.goto(base + '/?' + query)
    await page.getByText(en['filter.emptyScope']).waitFor()
    assert.equal(await page.locator('.video-item').count(), 0)
    await clearScope.click()
    await total(18)
    scope([], [])
  }
  // A rename should be suggested only after scanning. Keep the original
  // video ID and its edits, then remove only records that are still missing.
  const checkMissingFiles = async () => {
    const testFiles = ['Rename', 'DeleteRow', 'DeleteDetail', 'Clear'].map((name) =>
      join(home.mount_path, name + suffix),
    )
    makeClip(testFiles[0], 'testsrc2=size=160x90:rate=12:duration=3')
    for (const file of testFiles.slice(1)) copyFileSync(testFiles[0], file)
    // Two unambiguous moves alongside four ambiguous records.
    for (const n of [1, 2]) {
      makeClip(join(home.mount_path, 'BeforeMove' + n + suffix), 'testsrc2=size=160x90:rate=12:duration=' + n)
    }
    const scan = async () => {
      await api('/scan-runs', { root_id: home.id })
      await waitForTasks()
    }
    await scan()
    const originals = (await api('/videos?q=BeforeMove')).items
    assert.equal(originals.length, 2)
    for (const file of originals) {
      renameSync(join(home.mount_path, file.filename), join(home.mount_path, 'Moved-' + file.filename))
    }
    const [src] = (await api('/videos?q=Rename')).items
    await api('/videos/' + src.id, { title: 'Keep this title' }, 'PATCH')
    const renamed = join(home.mount_path, 'After rename' + suffix)
    renameSync(testFiles[0], renamed)
    for (const [i, file] of testFiles.slice(1).entries()) renameSync(file, join(dir, 'absent' + i + suffix))
    await scan()
    await page.goto(base + '/libraries')
    const row = (path) => page.locator('.setting').filter({ hasText: path })
    await click(en['lib.menu'].replace('{name}', movies.name))
    await role('menuitem', en['lib.bulkRelink']).click()
    await click(en['lib.relinkSelect'].replace('{count}', '2'), dialog)
    await click(en['lib.ambiguous'] + ' · 4', dialog)
    assert.equal(await dialog.locator('.relink-list > li').count(), 4)
    assert.equal(await dialog.getByRole('checkbox').count(), 0)
    await click(en['lib.relinkReview'].replace('{count}', '2'), dialog)
    assert.equal(await dialog.locator('.relink-list > li').count(), 2)
    await click(en['lib.relinkConfirm.other'].replace('{count}', '2'), dialog)
    await dialog.getByText(en['lib.relinked.other'].replace('{count}', '2')).waitFor()
    await page.keyboard.press('Escape')
    await dialog.waitFor({ state: 'hidden' })
    for (const file of originals) {
      const updated = await api('/videos/' + file.id)
      assert.equal(updated.filename, 'Moved-' + file.filename)
      assert.equal(updated.title, file.title)
      renameSync(join(home.mount_path, updated.filename), join(dir, updated.filename))
    }
    await scan()
    for (const file of originals) {
      const path = '/videos/' + file.id
      const current = await api(path)
      await api(path, { revision: current.updated_at, version: current.source_version }, 'DELETE')
    }
    await click(en.relink, row(testFiles[0]))
    await dialog.getByText(en.relinkMatchesHint).waitFor()
    const choice = dialog.locator('.candidate').filter({ hasText: renamed })
    await choice.waitFor()
    assert.equal(await dialog.locator('.candidate').count(), 1)
    await choice.click()
    await dialog.getByText(en.merge).waitFor()
    assert.equal((await api('/videos/' + src.id)).status, 'missing')
    await click(en.chooseAnother, dialog)
    await click(en.indexed, dialog)
    await dialog.getByLabel(en.findFile).fill('After rename')
    await choice.waitFor()
    await click(en.relinkMatches, dialog)
    await choice.click()
    await click(en.relink, dialog)
    await dialog.waitFor({ state: 'hidden' })
    const linked = await api('/videos/' + src.id)
    assert.equal(linked.filename, 'After rename' + suffix)
    assert.equal(linked.title, 'Keep this title')
    renameSync(renamed, join(dir, 'renamed' + suffix))
    await scan()
    await row(renamed).waitFor()
    await click(en.relink, row(renamed))
    await dialog.getByText(en.noRelinkMatches).waitFor()
    await click(en.close, dialog)
    await dialog.waitFor({ state: 'hidden' })
    const confirm = role('dialog', en['lib.deleteMissing'])
    await click(en.delete, row(testFiles[1]))
    await confirm.getByText(en['lib.missingRemoval']).waitFor()
    await click(en.cancel, confirm)
    await confirm.waitFor({ state: 'hidden' })
    assert.equal((await api('/videos?status=missing')).total, 4)
    await click(en.delete, row(testFiles[1]))
    await click(en.delete, confirm)
    await row(testFiles[1]).waitFor({ state: 'hidden' })
    await row(testFiles[2]).getByRole('link').click()
    await click(en.delete, page.locator('.notice').filter({ hasText: en.missing }))
    await click(en.delete, confirm)
    await page.waitForURL('**/libraries')
    await row(testFiles[3]).waitFor()
    const clear = en['lib.clearMissing']
    const bulk = await openLibrary(movies, clear)
    await bulk
      .getByText(en['lib.clearMissingHint.other'].replace('{count}', '2').replace('{name}', movies.name))
      .waitFor()
    // The list refreshes over SSE, but the open confirmation must not.
    await api('/videos/' + src.id, { title: 'Updated while confirming' }, 'PATCH')
    await row(renamed).getByText('Updated while confirming').waitFor()
    await checkConflict('/libraries/' + movies.id + '/missing', clear, bulk)
    assert.ok(await role('button', clear, bulk).isDisabled())
    await click(en.cancel, bulk)
    await bulk.waitFor({ state: 'hidden' })
    assert.equal((await api('/videos?status=missing')).total, 2)
    await openLibrary(movies, clear)
    await click(clear, bulk)
    await bulk.waitFor({ state: 'hidden' })
    assert.equal((await api('/videos?status=missing')).total, 0)
    assert.equal((await api('/videos')).total, 18)
    await click(en['lib.menu'].replace('{name}', movies.name))
    assert.ok(await role('menuitem', clear).isDisabled())
    await page.keyboard.press('Escape')
    await nav(en.home)
  }
  await checkMissingFiles()
  // Simulate a manual cross-root move outside the application. Only scan the old root.
  const moved = join(roots[2], 'Moved' + suffix)
  renameSync(
    join(folders.find((folder) => folder.id === original.media_root_id).mount_path, original.relative_path),
    moved,
  )
  await api('/scan-runs', { root_id: original.media_root_id })
  await nav(en.libraries)
  await click(en.relink)
  await click(en.browseFiles, dialog)
  await role('combobox', en.roots, dialog).click()
  await page.getByRole('option').filter({ hasText: 'Empty' }).click()
  await dialog.getByText('Moved' + suffix).click()
  await dialog.getByText(en.unindexed).waitFor()
  await img('preview')
  await click(en.cancel, dialog)
  await dialog.waitFor({ state: 'hidden' })
  assert.equal((await api('/videos/' + original.id)).status, 'missing')
  assert.equal((await api('/videos?root=' + empty.id)).total, 0)
  await click(en.relink)
  await click(en.browseFiles, dialog)
  await role('combobox', en.roots, dialog).click()
  await page.getByRole('option').filter({ hasText: 'Empty' }).click()
  await dialog.getByText('Moved' + suffix).click()
  await click(en.relink, dialog)
  await dialog.waitFor({ state: 'hidden' })
  const checkBinding = async (library) => {
    const matches = await api('/videos?root=' + empty.id)
    assert.equal(matches.total, 1)
    const [bound] = matches.items
    assert.equal(bound.id, original.id)
    assert.equal(bound.title, zh.markers)
    assert.equal(bound.markers[0].position_ms, 3250)
    assert.equal(new URL(bound.markers[0].thumbnail_url, base).href, markerURL)
    const folder = (await api('/roots')).find((item) => item.id === empty.id)
    assert.equal(folder.library_id, library.id)
    assert.equal(folder.external_playback_prefix, empty.external_playback_prefix)
  }
  await checkBinding(trips)
  const combined = '/videos?library=' + movies.id + '&root=' + empty.id
  assert.equal((await api(combined)).total, 18)
  assert.equal((await api(combined + '&favorite=1')).total, 1)
  const moveRoot = async (root, from, to) =>
    api('/roots/' + root.id + '/move', {
      from_library_id: from.id,
      library_id: to.id,
      revision: (await api('/libraries/' + from.id)).updated_at,
    })
  const move = role('dialog', en['lib.move'])
  const staleSource = await openLibrary(trips)
  await click(en['lib.move'], staleSource)
  await move.waitFor()
  await moveRoot(home, movies, trips)
  await move.getByText(en['error.conflict']).waitFor()
  assert.ok(await role('button', en['lib.moveAction'], move).isDisabled())
  await click(en.cancel, move)
  await move.waitFor({ state: 'hidden' })
  assert.ok(await role('button', en.save, staleSource).isDisabled())
  await click(en.cancel, staleSource)
  await staleSource.waitFor({ state: 'hidden' })
  await moveRoot(home, trips, movies)
  await page.reload()
  // Commit another move before the first response reaches the draft. The
  // editor must keep the revision from its own move even after refetching.
  const racingSource = await openLibrary(trips)
  await racingSource.getByLabel(en['lib.name']).fill('Earlier draft')
  await click(en['lib.move'], racingSource)
  await role('combobox', en['lib.destination'], move).click()
  await role('option', movies.name).click()
  await page.route(
    base + '/api/roots/' + empty.id + '/move',
    async (route) => {
      const response = await route.fetch()
      assert.ok(response.ok())
      await moveRoot(home, movies, trips)
      await route.fulfill({ response })
    },
    { times: 1 },
  )
  await click(en['lib.moveAction'], move)
  await move.waitFor({ state: 'hidden' })
  await racingSource.getByText(en['error.conflict']).waitFor()
  assert.equal(await racingSource.getByLabel(en['lib.name']).inputValue(), 'Earlier draft')
  assert.ok(await role('button', en.save, racingSource).isDisabled())
  await click(en.cancel, racingSource)
  await racingSource.waitFor({ state: 'hidden' })
  await moveRoot(home, trips, movies)
  await moveRoot(empty, movies, trips)
  await page.reload()
  const source = await openLibrary(trips)
  await source.getByLabel(en['lib.name']).fill('Draft')
  const beforeMoveHeight = await dialogHeight(source)
  await click(en['lib.move'], source)
  await role('combobox', en['lib.destination'], move).click()
  await role('option', movies.name).click()
  await click(en['lib.moveAction'], move)
  await move.waitFor({ state: 'hidden' })
  await source.getByText(en['lib.emptyFolders']).waitFor()
  assert.equal(await dialogHeight(source), beforeMoveHeight)
  assert.equal(await source.getByLabel(en['lib.name']).inputValue(), 'Draft')
  assert.ok(await role('button', en.save, source).isEnabled())
  await click(en.cancel, source)
  await source.waitFor({ state: 'hidden' })
  await checkBinding(movies)
  assert.equal((await api('/videos?library=' + trips.id)).total, 0)
  assert.equal((await api('/videos?library=' + trips.id + '&root=' + empty.id)).total, 1)
  const destination = await openLibrary(movies)
  await role('button', en['lib.addFolder'], destination).waitFor()
  await img('library-sources')
  await checkLibraryTabs(destination)
  await img('library-settings')
  const patterns = role('textbox', en['lib.ignorePatterns'], destination)
  assert.equal(await patterns.inputValue(), ignored.join('\n'))
  await patterns.fill('**/[')
  await libraryTab(destination, en['lib.sources'])
  assert.ok(await role('button', en['lib.scanFolder'], destination).first().isDisabled())
  await libraryTab(destination, en.settings)
  assert.equal(await patterns.inputValue(), '**/[')
  await patterns.fill(ignored.join('\n'))
  await libraryTab(destination, en['lib.sources'])
  assert.ok(await role('button', en['lib.scanFolder'], destination).first().isEnabled())
  const travelScope = role(
    'switch',
    en['lib.includeSubfolders'],
    destination.locator('.lib-folder').filter({ hasText: travel.mount_path }),
  )
  assert.equal(await travelScope.isChecked(), false)
  await travelScope.click()
  await libraryTab(destination, en.settings)
  await setThumbnailMode(destination, 'auto')
  await click(en.thumbnail, destination)
  await checkThumbnailBadges(destination, en, 'auto')
  await libraryTab(destination, en['lib.sources'])
  assert.equal(await travelScope.isChecked(), true)
  const homeFolder = destination.locator('.lib-folder').filter({ hasText: home.mount_path })
  assert.ok(await role('button', en['lib.scanFolder'], homeFolder).isDisabled())
  const [removedVideo] = (await api('/videos?root=' + home.id)).items
  assert.ok(removedVideo.thumbnail_url)
  const sourceFile = join(home.mount_path, removedVideo.relative_path)
  const sourceBytes = readFileSync(sourceFile)
  const expectGone = async (url) => assert.equal((await fetch(new URL(url, base))).status, 404, url)
  await click(en['lib.removeFolder'], homeFolder)
  const remove = role('dialog', en['lib.removeFolder'])
  await click(en['lib.removeFolder'], remove)
  await remove.waitFor({ state: 'hidden' })
  assert.equal((await api('/videos/' + removedVideo.id)).thumbnail_url, removedVideo.thumbnail_url)
  await saveLibrary(destination)
  assert.equal((await api('/libraries/' + movies.id)).thumbnail_mode, 'auto')
  assert.equal((await api('/roots')).find((item) => item.id === travel.id).include_subfolders, true)
  assert.equal((await api('/videos?root=' + home.id)).total, 0)
  assert.ok(!(await api('/roots')).some((folder) => folder.id === home.id))
  await expectGone('/api/videos/' + removedVideo.id)
  await expectGone(removedVideo.thumbnail_url)
  assert.deepEqual(readFileSync(sourceFile), sourceBytes)
  await checkBinding(movies)
  const scanTravel = async () => {
    await api('/scan-runs', { root_id: travel.id })
    await waitForTasks()
    const nested = await api('/videos?q=Excluded')
    assert.equal(nested.total, 1)
    return nested.items[0]
  }
  const [existing] = (await api('/videos?root=' + travel.id)).items
  assert.ok(existing.thumbnail_url)
  const indexed = await scanTravel()
  assert.equal(indexed.status, 'ready')
  assert.ok(indexed.thumbnail_url)
  assert.equal((await fetch(base + indexed.thumbnail_url)).headers.get('content-type'), 'image/jpeg')
  assert.equal((await api('/videos/' + existing.id)).thumbnail_url, existing.thumbnail_url)
  for (const include of [false, true]) {
    const editor = await openLibrary(movies)
    await travelScope.click()
    assert.equal(await travelScope.isChecked(), include)
    await saveLibrary(editor)
    const rescanned = await scanTravel()
    assert.equal(rescanned.id, indexed.id)
    assert.equal(rescanned.status, include ? 'ready' : 'missing')
  }
  for (const exclude of [true, false]) {
    const editor = await openLibrary(movies)
    const rules = exclude ? [...ignored, 'nested/'] : ignored
    await libraryTab(editor, en.settings)
    await role('textbox', en['lib.ignorePatterns'], editor).fill(rules.join('\n'))
    await click(en['lib.ignorePatterns'], editor)
    await saveLibrary(editor)
    const rescanned = await scanTravel()
    assert.equal(rescanned.id, indexed.id)
    assert.equal(rescanned.status, exclude ? 'missing' : 'ready')
  }
  const readd = await openLibrary(movies)
  await pickFolder(readd, mounts[0], 'Home', true, 'season')
  await libraryTab(readd, en.settings)
  assert.equal(await thumbnailMode(readd).innerText(), en['lib.thumbnailMode.auto'])
  await checkThumbnailBadges(readd, en, 'auto')
  await setThumbnailMode(readd, 'disabled')
  await saveLibrary(readd)
  assert.equal((await api('/libraries/' + movies.id)).thumbnail_mode, 'disabled')
  const newHome = (await api('/roots')).find((folder) => folder.mount_path === home.mount_path)
  assert.notEqual(newHome.id, home.id)
  assert.equal(newHome.external_playback_prefix, null)
  assert.equal(newHome.scan, null)
  assert.equal((await api('/videos?root=' + newHome.id)).total, 0)
  await api('/scan-runs', { root_id: newHome.id })
  await waitForTasks()
  const rescannedHome = await api('/videos?root=' + newHome.id)
  const fresh = rescannedHome.items.find((video) => video.relative_path === removedVideo.relative_path)
  assert.notEqual(fresh.id, removedVideo.id)
  assert.notEqual(fresh.media_file_id, removedVideo.media_file_id)
  assert.equal(fresh.thumbnail_url, null)
  await checkFilenameRules(unsorted, moved)
  const beforeGlobal = (await api('/jobs?type=thumbnail')).total
  await click(en['lib.generate'])
  await page.waitForURL('**/tasks?tab=queue&type=thumbnail')
  await waitForTasks()
  assert.equal((await api('/jobs?type=thumbnail')).total, beforeGlobal + 3)
  assert.ok((await api('/videos?library=' + unsorted.id)).items.every((video) => video.thumbnail_url))
  assert.ok((await api('/videos?root=' + newHome.id)).items.every((video) => !video.thumbnail_url))
  await page.goto(base + '/videos/' + existing.id)
  await click(en.more)
  assert.ok(await role('menuitem', en.generateThumbnail).isDisabled())
  assert.ok(await role('menuitem', en.uploadThumbnail).isEnabled())
  await role('menuitem', en.viewThumbnail).click()
  await checkThumbnailPreview(new URL(existing.thumbnail_url, base).href)
  await click(en.close, dialog)
  await dialog.waitFor({ state: 'hidden' })
  await nav(en.libraries)
  const discard = await openLibrary(unsorted, en['lib.delete'])
  await click(en['lib.delete'], discard)
  await discard.waitFor({ state: 'hidden' })
  assert.equal((await api('/libraries')).length, 2)
  await nav(en.settings)
  await role('combobox', en.language, preferences).click()
  await role('option', zh.native).click()
  await heading(zh.settings).waitFor()
  assert.ok(await role('button', zh.saveSettings).isDisabled())
  await nav(zh.home)
  await heading(zh.home).waitFor()
  await checkSort('added', 'desc', zh)
  await img('grid')
  await role('combobox', zh.sort).click()
  for (const key of ['created', 'modified', 'added']) await role('option', zh[key]).waitFor()
  await img('time-sort')
  await page.keyboard.press('Escape')
  await role('option', zh.added).waitFor({ state: 'hidden' })
  // Older videos still have thumbnails. The re-added folder has only been scanned.
  await click(zh.desc)
  await checkSort('added', 'asc', zh)
  await previewThumbnail(zh)
  await img('thumbnail-preview')
  await click(zh.close, dialog)
  await dialog.waitFor({ state: 'hidden' })
  await nav(zh.settings)
  await role('button', zh.saveSettings).waitFor()
  await img('cn-settings')
  await click(zh.help, preferences)
  await checkLauncherHelp(zh)
  await page.reload()
  await role('button', zh.saveSettings).waitFor()
  assert.equal(await role('combobox', zh.language, preferences).innerText(), zh.native)
  assert.equal(await page.getByLabel(zh.maxEdge).count(), 0)
  await nav(zh.libraries)
  await heading(zh.libraries).waitFor()
  await role('button', zh['lib.menu'].replace('{name}', movies.name)).waitFor()
  await img('cn-libraries')
  await click(zh['lib.menu'].replace('{name}', movies.name))
  assert.ok(await role('menuitem', zh['lib.generate']).isDisabled())
  assert.ok(await role('menuitem', zh['lib.clearThumbnails']).isEnabled())
  await role('menuitem', zh.edit).click()
  await libraryTab(dialog, zh.settings)
  await checkThumbnailBadges(dialog, zh, 'disabled')
  assert.equal(await dialog.getByLabel(zh.maxEdge).inputValue(), '163')
  await click(zh.cancel, dialog)
  await dialog.waitFor({ state: 'hidden' })
  await nav(zh.home)
  await role('button', zh['filter.scope'], scopeBar).waitFor()
  await page.setViewportSize({ width: 390, height: 844 })
  await img('mobile')
  await click(zh['filter.resolution'])
  await role('menuitemcheckbox', zh['filter.resolution.2160']).click()
  await page.getByText(zh.noneFound, { exact: true }).waitFor()
  assert.equal(resolutionParam(), '2160')
  await role('menuitem', zh['filter.reset']).click()
  await page.waitForURL((url) => !url.searchParams.has('resolution'))
  await click(zh['filter.scope'], scopeBar)
  const mobileScope = role('dialog', zh['filter.scope'])
  await role('checkbox', travel.name, mobileScope).click()
  await img('scope-mobile')
  await page.setViewportSize({ width: 750, height: 375 })
  await page.waitForFunction(() => {
    const dialog = document.querySelector('.scope-panel')
    const rect = dialog.getBoundingClientRect()
    return (
      rect.top >= 0 &&
      rect.bottom <= innerHeight &&
      [...dialog.querySelectorAll('.scope-scroll')].every((list) => list.clientHeight >= 100)
    )
  })
  assert.ok(await role('checkbox', travel.name, mobileScope).isChecked())
  await page.setViewportSize({ width: 390, height: 844 })
  await page.keyboard.press('Escape')
  await mobileScope.waitFor({ state: 'hidden' })
  await nav(zh.tags)
  await heading(zh.tags).waitFor()
  await records.first().waitFor()
  await img('tags-mobile')
  await page.goto(base + '/videos/' + original.id)
  await role('button', zh.openExternal).waitFor()
  const header = page.locator('.detail .heading')
  assert.equal(
    await header.evaluate((el) => el.firstElementChild.offsetTop === el.lastElementChild.offsetTop),
    true,
  )
  await checkExternalMenu(zh)
  await img('mobile-external')
  await page.keyboard.press('Escape')
  await role('menuitem', zh.trouble).waitFor({ state: 'hidden' })
  await checkExternalMenu(zh, zh.name)
  await img('mobile-marker-external')
  await page.keyboard.press('Escape')
  await role('menuitem', zh.trouble).waitFor({ state: 'hidden' })
  await page.setViewportSize({ width: 1366, height: 830 })
  await nav(zh.libraries)
  const movedBytes = readFileSync(moved)
  const discardMovies = await openLibrary(movies, zh['lib.delete'], zh)
  await click(zh['lib.delete'], discardMovies)
  await discardMovies.waitFor({ state: 'hidden' })
  assert.deepEqual(
    (await api('/libraries')).map((library) => library.id),
    [trips.id],
  )
  assert.deepEqual(await api('/roots'), [])
  assert.equal((await api('/videos')).total, 0)
  assert.equal((await api('/jobs')).total, 0)
  assert.equal((await api('/scan-runs')).total, 0)
  await expectGone('/api/videos/' + original.id)
  await expectGone(markerURL)
  await expectGone(movies.cover_url)
  assert.deepEqual(readFileSync(moved), movedBytes)
  console.log('issues', errors)
  assert.equal(errors.length, 0)
  console.log('browser acceptance passed')
}
run()
  .catch(async (err) => {
    console.error(err)
    if (page) {
      console.log((await page.locator('body').innerText()).slice(0, 700))
      await img('issue')
    }
    process.exitCode = 1
  })
  .finally(async () => {
    await browser?.close()
    if (server.pid && server.exitCode === null) {
      const ended = new Promise((r) => server.once('exit', r))
      server.kill()
      await ended
    }
    if (dirname(realpathSync(dir)) === realpathSync(tmp) && dir.startsWith(join(tmp, 'smoke-')))
      rmSync(dir, { recursive: true, force: true, maxRetries: 5 })
  })
