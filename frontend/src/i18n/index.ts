// SPDX-License-Identifier: AGPL-3.0-only

import i18n from 'i18next'
import { initReactI18next } from 'react-i18next'
import en from './en.json'
import fr from './fr.json'

export const LANGUAGES = [
  { code: 'en', label: 'English' },
  { code: 'fr', label: 'Français' },
]

const STORAGE_KEY = 'findiff_language'

function detectLanguage(): string {
  try {
    const stored = localStorage.getItem(STORAGE_KEY)
    if (stored) return stored
  } catch {
    // localStorage unavailable — fall through to browser default
  }
  return navigator.language?.startsWith('fr') ? 'fr' : 'en'
}

i18n.use(initReactI18next).init({
  resources: {
    en: { translation: en },
    fr: { translation: fr },
  },
  lng: detectLanguage(),
  fallbackLng: 'en',
  interpolation: { escapeValue: false },
})

document.documentElement.lang = i18n.language

i18n.on('languageChanged', (lng) => {
  document.documentElement.lang = lng // screen readers pick their voice from this
  try {
    localStorage.setItem(STORAGE_KEY, lng)
  } catch {
    // per-viewer convenience only; safe to ignore if storage is blocked
  }
})

export default i18n
