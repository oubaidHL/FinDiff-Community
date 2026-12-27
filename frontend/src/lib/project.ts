// SPDX-License-Identifier: AGPL-3.0-only

// Where the source code of this program is. If you change FinDiff and let other people use it over a
// network, the AGPL asks you to offer them your source: put the address of your own copy here.
export const PROJECT_URL = 'https://github.com/NETWORKINI/FinDiff'

// The tag of a release; any other build (a plain `go build` reports "dev") points at the main branch.
const ref = (version?: string) => (version && /^\d+\.\d+\.\d+$/.test(version) ? `v${version}` : 'main')

export const sourceUrl = (version?: string) => `${PROJECT_URL}/tree/${ref(version)}`
export const sourceFile = (file: string, version?: string) => `${PROJECT_URL}/blob/${ref(version)}/${file}`

// The release notes of the running version; the list of all releases for any other build.
export const releaseUrl = (version?: string) =>
  ref(version) === 'main' ? `${PROJECT_URL}/releases` : `${PROJECT_URL}/releases/tag/${ref(version)}`
