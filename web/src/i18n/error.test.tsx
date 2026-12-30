import { describe, expect, it } from 'vitest'
import { renderHook } from '@testing-library/react'
import type { ReactNode } from 'react'
import { ApiError } from '@/api/client'
import { I18nProvider, useErrorMessage } from './index'
import { translate } from './index'

const wrapper = ({ children }: { children: ReactNode }) => <I18nProvider>{children}</I18nProvider>

describe('useErrorMessage', () => {
  it('maps API error codes to localized messages', () => {
    const { result } = renderHook(() => useErrorMessage(), { wrapper })
    expect(result.current(new ApiError(401, 'invalid_credentials', 'bad password'))).toBe('Incorrect password.')
    expect(result.current(new ApiError(409, 'repo_exists', 'exists'))).toBe('A repository with this name already exists.')
  })

  it('falls back to the raw message for unknown codes and errors', () => {
    const { result } = renderHook(() => useErrorMessage(), { wrapper })
    expect(result.current(new ApiError(500, 'brand_new_code', 'Server said no'))).toBe('Server said no')
    expect(result.current(new Error('boom'))).toBe('boom')
    expect(result.current('nonsense')).toBe('The server hit an unexpected error.')
  })

  it('translates parameterized messages', () => {
    expect(translate('en', 'dashboard.repoCount', { count: 4 })).toBe('4 repositories')
    expect(translate('zh-CN', 'dashboard.repoCount', { count: 4 })).toBe('4 个仓库')
  })
})
