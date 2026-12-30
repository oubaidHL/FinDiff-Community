// SPDX-License-Identifier: AGPL-3.0-only

import { expect, test } from '@playwright/test'
import { context, login } from './helpers'

const ctx = context()

test('the About page links to GitHub, copies the debug info and calls no other server', async ({ page, context: browser }) => {
  await browser.grantPermissions(['clipboard-read', 'clipboard-write'])
  const outside: string[] = []
  page.on('request', (r) => {
    if (/^https?:/.test(r.url()) && !r.url().startsWith(ctx.baseURL)) outside.push(r.url())
  })
  await login(page, ctx.admin.username, ctx.admin.password)
  await page.goto('/about')

  await expect(page.getByRole('link', { name: 'Star on GitHub' })).toHaveAttribute('href', 'https://github.com/NETWORKINI/FinDiff')
  await expect(page.getByRole('link', { name: 'Release notes' })).toBeVisible()

  // the author's links sign the story: a plain link in a new tab, nothing loaded from LinkedIn
  const linkedIn = page.getByRole('link', { name: 'LinkedIn profile' })
  await expect(linkedIn).toHaveAttribute('href', 'https://www.linkedin.com/in/oubaidhlaimi')
  await expect(linkedIn).toHaveAttribute('target', '_blank')
  await expect(linkedIn).toHaveAttribute('rel', 'noopener noreferrer')
  await expect(page.getByRole('link', { name: 'GitHub profile' })).toHaveAttribute('href', 'https://github.com/oubaidHL')
  await expect(page.getByRole('main').getByRole('heading', { level: 2 })).toHaveText(['Version', 'Free and open source', 'What FinDiff does', 'Why FinDiff exists', 'Built by', 'Licence'])

  await page.getByRole('button', { name: 'Copy debug info' }).click()
  await expect(page.getByText('Copied. Paste it into your bug report.')).toBeVisible()
  const text = await page.evaluate(() => navigator.clipboard.readText())
  expect(text).toMatch(/^FinDiff: dev.*\nServer: \w+\/\w+, go1\./)
  expect(text).not.toContain('127.0.0.1')

  await page.evaluate(() => localStorage.setItem('findiff_language', 'fr'))
  await page.reload()
  await expect(page.getByRole('link', { name: 'Mettre une étoile sur GitHub' })).toBeVisible()
  await expect(page.getByRole('link', { name: 'Profil LinkedIn' })).toHaveAttribute('href', 'https://www.linkedin.com/in/oubaidhlaimi')
  expect(outside).toEqual([])
})
