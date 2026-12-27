// SPDX-License-Identifier: AGPL-3.0-only

import { api } from './client'

export interface UntickedColumn {
  database: string
  table: string
  column: string
}

export const noticesApi = {
  untickedColumns: () => api.get<UntickedColumn[]>('/notices/unticked-columns'),
  dismissUntickedColumns: () => api.delete<{ status: string }>('/notices/unticked-columns'),
}
