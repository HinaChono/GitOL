import { describe, expect, it } from 'vitest'
import { en } from './en'
import { zhCN } from './zh-CN'
import { translate } from './index'

describe('i18n dictionaries', () => {
  it('en and zh-CN have exactly the same keys', () => {
    expect(Object.keys(zhCN).sort()).toEqual(Object.keys(en).sort())
  })
  it('interpolates variables and falls back to en', () => {
    expect(translate('en', 'dashboard.repoCount', { count: 3 })).toBe('3 repositories')
    expect(translate('zh-CN', 'dashboard.repoCount', { count: 3 })).toBe('3 个仓库')
    expect(translate('en', 'missing.key')).toBe('missing.key')
  })
})
