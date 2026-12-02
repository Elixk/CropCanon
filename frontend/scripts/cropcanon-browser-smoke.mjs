// Real browser/DOMPurify checks. No business services or saved browser profile.
// Run: node scripts/cropcanon-browser-smoke.mjs
// Set CROPCANON_BROWSER_BIN when Edge is not at its Windows default location.
import { createServer } from 'vite'
import vue from '@vitejs/plugin-vue'
import { spawn } from 'node:child_process'
import { mkdtemp, readFile, rm } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { dirname, join, resolve, basename } from 'node:path'
import { fileURLToPath } from 'node:url'
import assert from 'node:assert/strict'

const root = resolve(dirname(fileURLToPath(import.meta.url)), '..')
const profile = await mkdtemp(join(tmpdir(), 'cropcanon-browser-'))
const pause = ms => new Promise(resolve => setTimeout(resolve, ms))
let server, browser, socket
try {
  server = await createServer({ root, configFile: false, cacheDir: join(profile, 'vite'), plugins: [vue()],
    resolve: { alias: { '@': join(root, 'src') } },
    server: { host: '127.0.0.1', port: 0, hmr: false, watch: null, fs: { allow: [root, profile] } }, appType: 'custom',
    optimizeDeps: { noDiscovery: true, include: ['vue', 'vue-i18n', 'pinia', 'dompurify', 'marked', 'marked-katex-extension', 'tdesign-vue-next', 'tdesign-icons-vue-next'] },
  })
  server.middlewares.use('/__cropcanon_audit', (_req, res) => {
    res.setHeader('Content-Type', 'text/html'); res.end('<!doctype html><html><body><main id="test"></main></body></html>')
  })
  await server.listen()
  const port = server.httpServer.address().port
  const executable = process.env.CROPCANON_BROWSER_BIN || 'C:/Program Files (x86)/Microsoft/Edge/Application/msedge.exe'
  browser = spawn(executable, ['--headless=new', '--no-first-run', '--disable-extensions', '--disable-background-networking', '--remote-debugging-port=0', `--user-data-dir=${profile}`, 'about:blank'], { windowsHide: true, stdio: 'ignore' })
  let launchError
  browser.on('error', error => { launchError = error })
  let debugPort
  for (let i = 0; i < 100; i++) {
    if (launchError) throw launchError
    try { debugPort = Number((await readFile(join(profile, 'DevToolsActivePort'), 'utf8')).split('\n')[0]); break } catch { await pause(100) }
  }
  assert.ok(debugPort, 'isolated browser did not start')
  const page = await (await fetch(`http://127.0.0.1:${debugPort}/json/new?http://127.0.0.1:${port}/__cropcanon_audit`, { method: 'PUT' })).json()
  socket = new WebSocket(page.webSocketDebuggerUrl)
  await new Promise((resolve, reject) => { socket.onopen = resolve; socket.onerror = reject })
  let seq = 0
  const pending = new Map()
  socket.onmessage = event => {
    const value = JSON.parse(event.data)
    if (value.method === 'Runtime.consoleAPICalled' && value.params.type === 'error') console.error('browser:', value.params.args.map(arg => arg.description || arg.value).join(' '))
    if (pending.has(value.id)) { pending.get(value.id)(value); pending.delete(value.id) }
  }
  const send = (method, params = {}) => new Promise((resolve, reject) => {
    const id = ++seq
    const timer = setTimeout(() => { pending.delete(id); reject(new Error(`CDP ${method} timed out`)) }, 120000)
    pending.set(id, value => { clearTimeout(timer); value.error ? reject(new Error(JSON.stringify(value.error))) : resolve(value.result) })
    socket.send(JSON.stringify({ id, method, params }))
  })
  await send('Runtime.enable')
  await send('Page.navigate', { url: `http://127.0.0.1:${port}/__cropcanon_audit` })
  for (let i = 0; i < 100; i++) {
    const ready = await send('Runtime.evaluate', { expression: 'Boolean(document.getElementById("test"))', returnByValue: true })
    if (ready.result.value) break
    if (i === 99) throw new Error('test page did not load')
    await pause(100)
  }
  const result = await send('Runtime.evaluate', { awaitPromise: true, returnByValue: true, expression: `(async () => {
    const { sanitizeMarkdownHTML } = await import('/src/utils/security.ts');
    const { renderChatMarkdown, createChatMarkdownRenderer } = await import('/src/utils/chatMarkdownRenderer.ts');
    const ref = { id: 'chunk-seven', knowledge_base_id: 'kb', knowledge_title: '<script>attack()</script>', metadata: { citation_id: 'S7' } };
    const html = renderChatMarkdown('事实 [S7] <span onclick="attack()">safe</span><script>attack()</script>', {
      renderer: createChatMarkdownRenderer(), escapeMarkdown: value => value, sanitizeHtml: sanitizeMarkdownHTML, knowledgeReferences: [ref]
    });
    const node = document.getElementById('test'); node.innerHTML = html;
    if (node.querySelector('script,[onclick]') || !node.querySelector('[data-chunk-id="chunk-seven"]')) throw new Error('real DOMPurify/citation regression: '+html);
    const { createApp, h, nextTick } = await import(${JSON.stringify('/@fs/' + join(profile, 'vite/deps/vue.js').replaceAll('\\', '/'))});
    const { default: Tool } = await import('/src/views/chat/components/ToolResultRenderer.vue');
    const payload = { matched:true, sql:'SELECT 1', summary_markdown:'one', rows:[{province:'广西',yield:1}], columns:[{key:'province',type:'string'},{key:'yield',type:'number'}] };
    for (const [answer, expected] of [[undefined,1],[payload,0],[{...payload,sql:'SELECT 2'},1]]) {
      const host = document.createElement('div'); document.body.append(host);
      const app = createApp({render:()=>h(Tool,{displayType:'agristats',toolData:{agristats:payload},answerAgriStats:answer})});
      app.config.globalProperties.$t = key => key;
      app.mount(host); await nextTick();
      if (host.querySelectorAll('.cc-agristats-card').length!==expected) throw new Error('statistics card duplication/loss');
      app.unmount(); host.remove();
    }
    return {passed:4, browser:navigator.userAgent, citation:node.querySelector('.citation-kb').textContent};
  })()` })
  if (result.exceptionDetails) throw new Error(result.exceptionDetails.exception?.description || result.exceptionDetails.text)
  assert.equal(result.result.value?.passed, 4)
  console.log(JSON.stringify(result.result.value))
} finally {
  socket?.close()
  // Only the child process launched above is terminated. Never inspect or stop
  // any existing Edge/Vite process or reuse the user's normal profile.
  if (browser && browser.exitCode === null) { browser.kill(); await pause(1000) }
  await server?.close()
  const safe = resolve(profile)
  if (dirname(safe) === resolve(tmpdir()) && basename(safe).startsWith('cropcanon-browser-')) {
    await rm(safe, { recursive: true, force: true, maxRetries: 3, retryDelay: 500 })
  }
}

