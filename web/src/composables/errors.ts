// SPDX-License-Identifier: MPL-2.0
import { useI18n } from 'vue-i18n'
import { ApiError } from '@/api/client'

/** Maps API errors to a user-facing sentence in the current language. */
export function useErrorText(): (e: unknown) => string {
  const { t } = useI18n()
  return (e: unknown) => {
    if (!(e instanceof ApiError)) return t('errors.generic')
    if (e.status === 0) return t('errors.network')
    switch (e.slug) {
      case 'forbidden':
        return t('errors.forbidden')
      case 'validation-failed':
        return t('errors.validation')
      case 'csrf-check-failed':
        return t('errors.csrf')
      case 'last-owner':
        return t('members.lastOwner')
      case 'second-factor-setup-required':
        return t('errors.secondFactorSetup')
      default:
        return e.problem?.detail ?? e.problem?.title ?? t('errors.generic')
    }
  }
}
