// SPDX-License-Identifier: AGPL-3.0-only

import { useTranslation } from 'react-i18next'
import { Bug, Code2, Coffee, Contact, GitPullRequest, Globe, MessagesSquare, Scale, Star } from 'lucide-react'
import PageHeader from '@/components/layout/PageHeader'
import VersionCard from '@/components/layout/VersionCard'
import { useVersion } from '@/hooks/useVersion'
import { PROJECT_URL, sourceFile, sourceUrl } from '@/lib/project'

export default function AboutPage() {
  const { t } = useTranslation()
  const { status } = useVersion()
  const features = t('about.features', { returnObjects: true }) as string[]
  const paragraphs = t('about.storyParagraphs', { returnObjects: true }) as string[]

  return (
    <div>
      <PageHeader title={t('about.title')} description={t('about.tagline')} />

      <div className="mx-auto max-w-2xl px-4 md:px-8 py-8">
        <VersionCard />

        <section className="mb-8 rounded-md border border-border bg-card p-5">
          <h2 className="mb-1 text-xs font-semibold uppercase tracking-wide text-muted-foreground">{t('about.communityHeading')}</h2>
          <p className="mb-4 text-sm text-muted-foreground">{t('about.communityDescription')}</p>
          <div className="flex flex-wrap gap-2">
            <LinkPill href={PROJECT_URL} icon={Star} label={t('about.starLabel')} accent />
            <LinkPill href={`${PROJECT_URL}/blob/main/CONTRIBUTING.md`} icon={GitPullRequest} label={t('about.contributeLabel')} />
            <LinkPill href={`${PROJECT_URL}/discussions`} icon={MessagesSquare} label={t('about.communityLabel')} />
            <LinkPill href={`${PROJECT_URL}/discussions/categories/report-a-bug`} icon={Bug} label={t('about.reportBugLabel')} />
          </div>
        </section>

        <section className="mb-8">
          <h2 className="mb-3 text-sm font-semibold uppercase tracking-wide text-muted-foreground">{t('about.featuresHeading')}</h2>
          <ul className="list-disc space-y-1.5 pl-5 text-sm leading-relaxed text-foreground">
            {features.map((f) => (
              <li key={f}>{f}</li>
            ))}
          </ul>
        </section>

        <section className="mb-8">
          <h2 className="mb-3 text-sm font-semibold uppercase tracking-wide text-muted-foreground">{t('about.storyHeading')}</h2>
          <div className="space-y-4">
            {paragraphs.map((p, i) => (
              <p key={i} className="text-sm leading-relaxed text-foreground">
                {p}
              </p>
            ))}
          </div>
        </section>

        <section className="mb-8 rounded-md border border-border bg-card p-5">
          <h2 className="mb-1 text-xs font-semibold uppercase tracking-wide text-muted-foreground">{t('about.developerHeading')}</h2>
          <p className="text-base font-semibold text-foreground">{t('about.developerName')}</p>
          <p className="mb-4 text-sm text-muted-foreground">{t('about.developerTitle')}</p>

          <div className="flex flex-wrap gap-2">
            <LinkPill href="https://github.com/oubaidHL" icon={Code2} label={t('about.githubLabel')} />
            <LinkPill href="https://www.linkedin.com/in/oubaidhlaimi" icon={Contact} label={t('about.linkedinLabel')} />
            <LinkPill href="https://findiff.fr" icon={Globe} label={t('about.websiteLabel')} />
            <LinkPill
              href="https://www.paypal.com/donate/?hosted_button_id=PVJE22LBFKJ8U"
              icon={Coffee}
              label={t('about.donateLabel')}
              accent
            />
          </div>
        </section>

        <section className="rounded-md border border-border bg-card p-5">
          <h2 className="mb-1 text-xs font-semibold uppercase tracking-wide text-muted-foreground">{t('about.licenseHeading')}</h2>
          <p className="text-sm font-medium text-foreground">{t('about.copyright')}</p>
          <p className="mt-1 text-sm text-muted-foreground">{t('about.licenseText')}</p>
          <p className="mb-4 mt-1 text-sm text-muted-foreground">{t('about.noWarranty')}</p>
          <div className="flex flex-wrap gap-2">
            <LinkPill href={sourceUrl(status?.current)} icon={Code2} label={t('about.sourceLabel')} />
            <LinkPill href={sourceFile('LICENSE', status?.current)} icon={Scale} label={t('about.licenseLabel')} />
            <LinkPill href={sourceFile('THIRD_PARTY_LICENSES', status?.current)} icon={Scale} label={t('about.thirdPartyLabel')} />
          </div>
        </section>
      </div>
    </div>
  )
}

function LinkPill({
  href,
  icon: Icon,
  label,
  accent,
}: {
  href: string
  icon: typeof Globe
  label: string
  accent?: boolean
}) {
  return (
    <a
      href={href}
      target="_blank"
      rel="noopener noreferrer"
      className={
        accent
          ? 'flex items-center gap-1.5 rounded-md bg-primary px-3 py-1.5 text-sm font-medium text-primary-foreground hover:opacity-90'
          : 'flex items-center gap-1.5 rounded-md border border-border px-3 py-1.5 text-sm font-medium text-foreground hover:bg-muted'
      }
    >
      <Icon size={14} /> {label}
    </a>
  )
}
