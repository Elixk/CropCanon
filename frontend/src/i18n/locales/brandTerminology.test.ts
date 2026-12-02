import assert from 'node:assert/strict'
import test from 'node:test'

import enUS from './en-US.ts'
import jaJP from './ja-JP.ts'
import koKR from './ko-KR.ts'
import ruRU from './ru-RU.ts'
import zhCN from './zh-CN.ts'
import zhTW from './zh-TW.ts'

type LocaleValue = string | Record<string, unknown> | unknown[]

function collectStrings(value: LocaleValue, path = ''): Array<{ path: string; value: string }> {
  if (typeof value === 'string') return [{ path, value }]
  if (Array.isArray(value)) {
    return value.flatMap((item, index) =>
      collectStrings(item as LocaleValue, `${path}[${index}]`),
    )
  }
  if (value && typeof value === 'object') {
    return Object.entries(value).flatMap(([key, item]) =>
      collectStrings(item as LocaleValue, path ? `${path}.${key}` : key),
    )
  }
  return []
}

// Strip wire-protocol, environment variable, header, and third-party registry
// identifiers that the runtime still honors for backward compatibility.
function withoutTechnicalBrandTokens(value: string): string {
  return value
    .replace(/\bWEKNORA_[A-Z0-9_]*\b/g, '')
    .replace(/\baud=weknora\b/gi, '')
    .replace(/\bX-WeKnora-Signature\b/g, '')
    .replace(/lyingbug\/weknora/gi, '')
}

const localeChecks = [
  { name: 'zh-CN', locale: zhCN },
  { name: 'zh-TW', locale: zhTW },
  { name: 'en-US', locale: enUS },
  { name: 'ko-KR', locale: koKR },
  { name: 'ja-JP', locale: jaJP },
  { name: 'ru-RU', locale: ruRU },
]

test('user-facing locale values use CropCanon brand terminology', () => {
  for (const check of localeChecks) {
    const legacyValues = collectStrings(check.locale)
      .filter(({ value }) => /weknora/i.test(withoutTechnicalBrandTokens(value)))
      .map(({ path, value }) => `${check.name}:${path}=${value}`)

    assert.deepEqual(
      legacyValues,
      [],
      `${check.name} still contains user-facing WeKnora brand strings`,
    )
  }
})
