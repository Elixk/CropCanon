import assert from 'node:assert/strict'
import { after, before, test } from 'node:test'
import { fileURLToPath } from 'node:url'
import { createServer, type ViteDevServer } from 'vite'
import { createPinia } from 'pinia'

let server: ViteDevServer
let useDeploymentCapabilitiesStore: typeof import('./deploymentCapabilities').useDeploymentCapabilitiesStore
let setMockCapabilitiesHandler: (fn: () => Promise<any>) => void

before(async () => {
  server = await createServer({
    configFile: false,
    plugins: [{
      name: 'deployment-capabilities-store-test',
      enforce: 'pre',
      resolveId(id) {
        if (id === '@/api/system' || id.endsWith('/api/system') || id.endsWith('/api/system/index.ts')) return '\0mock-system-api'
        if (id === '@/stores/auth' || id.endsWith('/stores/auth') || id.endsWith('/stores/auth.ts')) return '\0mock-auth-store'
      },
      load(id) {
        if (id === '\0mock-system-api') {
          return `
            let handler = async () => ({ data: { edition: 'standard', capabilities: {} } });
            export function __setHandler(fn) { handler = fn; }
            export function getDeploymentCapabilities() { return handler(); }
          `
        }
        if (id === '\0mock-auth-store') {
          return `export function useAuthStore() { return { isLiteMode: false }; }`
        }
      },
    }],
    optimizeDeps: { noDiscovery: true, entries: [] },
    resolve: { alias: { '@': fileURLToPath(new URL('../', import.meta.url)) } },
    server: { middlewareMode: true, hmr: false },
    appType: 'custom',
  })
  const mockApi = await server.ssrLoadModule('\0mock-system-api')
  setMockCapabilitiesHandler = mockApi.__setHandler
  ;({ useDeploymentCapabilitiesStore } = await server.ssrLoadModule('/src/stores/deploymentCapabilities.ts'))
})

after(async () => {
  await server?.close()
})

test('failed capability probe does not lock loaded=true and recovers on retry', async () => {
  let calls = 0
  setMockCapabilitiesHandler(async () => {
    calls += 1
    if (calls === 1) {
      throw new Error('401 Unauthorized')
    }
    return {
      data: {
        edition: 'cropcanon',
        capabilities: {
          organizations: { supported: false, reason: 'not_supported_in_cropcanon' },
          'integrations.im': { supported: false, reason: 'not_supported_in_cropcanon' },
          'integrations.embed': { supported: false, reason: 'not_supported_in_cropcanon' },
          'settings.sandbox': { supported: false, reason: 'not_supported_in_cropcanon' },
        },
      },
    }
  })

  const store = useDeploymentCapabilitiesStore(createPinia())
  await store.ensureLoaded()
  assert.equal(calls, 1)
  assert.equal(store.loaded, false)
  assert.equal(store.edition, '')
  assert.equal(store.loadError, '401 Unauthorized')

  await store.ensureLoaded()
  assert.equal(calls, 2)
  assert.equal(store.loaded, true)
  assert.equal(store.edition, 'cropcanon')
  assert.equal(store.loadError, '')
  assert.equal(store.isSupported('organizations'), false)
  assert.equal(store.isSupported('integrations.im'), false)
  assert.equal(store.isSupported('integrations.embed'), false)

  // Cached once loaded successfully
  await store.ensureLoaded()
  assert.equal(calls, 2)

  // reset() allows reloading after login/logout
  store.reset()
  assert.equal(store.loaded, false)
  assert.equal(store.edition, '')
  await store.ensureLoaded()
  assert.equal(calls, 3)
  assert.equal(store.loaded, true)
})
