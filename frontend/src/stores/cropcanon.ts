import { ref } from 'vue'
import { defineStore } from 'pinia'
import type { CropCanonQAControls } from '@/api/cropcanon'

const STORAGE_KEY = 'cropcanon_research_controls_v1'

interface PersistedControls {
  cropScope: string[]
  auditMode: boolean
  enableMultiHop: boolean
  enableVerification: boolean
}

function loadPersisted(): PersistedControls {
  try {
    const raw = localStorage.getItem(STORAGE_KEY)
    if (!raw) {
      return {
        cropScope: [],
        auditMode: false,
        enableMultiHop: true,
        enableVerification: true,
      }
    }
    const parsed = JSON.parse(raw)
    return {
      cropScope: Array.isArray(parsed.cropScope)
        ? parsed.cropScope.filter((item: unknown): item is string => typeof item === 'string' && item.trim().length > 0)
        : [],
      auditMode: Boolean(parsed.auditMode),
      enableMultiHop: parsed.enableMultiHop !== false,
      enableVerification: parsed.enableVerification !== false,
    }
  } catch {
    return {
      cropScope: [],
      auditMode: false,
      enableMultiHop: true,
      enableVerification: true,
    }
  }
}

export const useCropCanonStore = defineStore('cropcanon', () => {
  const initial = loadPersisted()
  const cropScope = ref<string[]>(initial.cropScope)
  const auditMode = ref<boolean>(initial.auditMode)
  const enableMultiHop = ref<boolean>(initial.enableMultiHop)
  const enableVerification = ref<boolean>(initial.enableVerification)
  const auditModeForbidden = ref<boolean>(false)

  const persist = () => {
    const payload: PersistedControls = {
      cropScope: cropScope.value,
      auditMode: auditMode.value,
      enableMultiHop: enableMultiHop.value,
      enableVerification: enableVerification.value,
    }
    try {
      localStorage.setItem(STORAGE_KEY, JSON.stringify(payload))
    } catch {
      /* ignore storage quota errors */
    }
    try {
      if (typeof window !== 'undefined' && typeof window.dispatchEvent === 'function') {
        window.dispatchEvent(new CustomEvent('cropcanon:controls-changed', { detail: payload }))
      }
    } catch {
      /* ignore non-browser SSR test environments */
    }
  }

  const setCropScope = (next: string[]) => {
    cropScope.value = next.filter((s) => s.trim().length > 0)
    persist()
  }

  const setSingleCrop = (slug: string) => {
    cropScope.value = slug ? [slug] : []
    persist()
  }

  const toggleCrop = (slug: string) => {
    if (!slug) {
      cropScope.value = []
    } else if (cropScope.value.includes(slug)) {
      cropScope.value = cropScope.value.filter((item) => item !== slug)
    } else {
      cropScope.value = [...cropScope.value, slug]
    }
    persist()
  }

  const setAuditMode = (enabled: boolean) => {
    auditMode.value = enabled
    if (!enabled) auditModeForbidden.value = false
    persist()
  }

  const setEnableMultiHop = (enabled: boolean) => {
    enableMultiHop.value = enabled
    persist()
  }

  const setEnableVerification = (enabled: boolean) => {
    enableVerification.value = enabled
    persist()
  }

  const markAuditModeForbidden = () => {
    auditModeForbidden.value = true
    auditMode.value = false
    persist()
  }

  const buildQAControls = (): CropCanonQAControls => ({
    ...(cropScope.value.length > 0 ? { crop_scope: [...cropScope.value] } : {}),
    audit_mode: auditMode.value,
    enable_multi_hop: enableMultiHop.value,
    enable_verification: enableVerification.value,
  })

  return {
    cropScope,
    auditMode,
    auditModeForbidden,
    enableMultiHop,
    enableVerification,
    setCropScope,
    setSingleCrop,
    toggleCrop,
    setAuditMode,
    setEnableMultiHop,
    setEnableVerification,
    markAuditModeForbidden,
    buildQAControls,
  }
})
