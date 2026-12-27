// SPDX-License-Identifier: AGPL-3.0-only

import { cloneElement, useEffect, useId, useMemo, useRef, useState, type ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import { Download, Upload, RefreshCw, Search, Sparkles, Loader2, FolderPlus, Folder, Network, X, Trash2, Eye, CheckCircle2 } from 'lucide-react'
import PageHeader from '@/components/layout/PageHeader'
import DatabaseSelect, { useDatabases } from '@/components/layout/DatabaseSelect'
import { databasesApi, type TableMetadata } from '@/api/databases'
import { mappingsApi, type TableMapping, type ColumnMapping } from '@/api/mappings'
import { groupsApi, type TableGroup } from '@/api/groups'
import { aiApi } from '@/api/ai'
import ScanSettings from '@/components/schema-manager/ScanSettings'
import WatchAll from '@/components/schema-manager/WatchAll'
import { ApiError, useAuth } from '@/hooks/useAuth'
import { useRememberedDatabase } from '@/hooks/useRememberedDatabase'
import { hasRole } from '@/lib/roles'
import { cn } from '@/lib/utils'
import ConfirmDialog from '@/components/ui/ConfirmDialog'
import NoDatabase from '@/components/ui/NoDatabase'
import CreateGroupDialog from '@/components/schema-manager/CreateGroupDialog'
import UnlistedTables from '@/components/schema-manager/UnlistedTables'

interface ClusterStatus {
  cluster: string[]
  state: 'ungrouped' | 'partial' | 'complete' | 'conflict'
  existingGroupId?: string
  existingGroupName?: string
  ungroupedMembers?: string[]
}

// A suggested FK cluster can already be fully, partially, or not at all
// grouped — classify it so the UI never offers to create a redundant
// duplicate group for tables that are already grouped together.
function classifyCluster(cluster: string[], mappingByTable: Map<string, TableMapping>, groupsById: Map<string, TableGroup>): ClusterStatus {
  const groupIds = new Set<string>()
  const ungroupedMembers: string[] = []

  for (const raw of cluster) {
    const gid = mappingByTable.get(raw)?.group_id
    if (gid) groupIds.add(gid)
    else ungroupedMembers.push(raw)
  }

  if (groupIds.size === 0) {
    return { cluster, state: 'ungrouped' }
  }
  if (groupIds.size > 1) {
    return { cluster, state: 'conflict' }
  }
  const [onlyGroupId] = groupIds
  const existingGroupName = groupsById.get(onlyGroupId)?.name
  if (ungroupedMembers.length === 0) {
    return { cluster, state: 'complete', existingGroupId: onlyGroupId, existingGroupName }
  }
  return { cluster, state: 'partial', existingGroupId: onlyGroupId, existingGroupName, ungroupedMembers }
}

export default function SchemaManagerPage() {
  const { t } = useTranslation()
  const { databases, loading: databasesLoading, failed: databasesFailed } = useDatabases()
  const { user } = useAuth()
  const isEditor = hasRole(user, 'editor')
  const [databaseId, setDatabaseId] = useRememberedDatabase(databases)
  const [tables, setTables] = useState<TableMetadata[]>([])
  const [mappings, setMappings] = useState<TableMapping[]>([])
  const [groups, setGroups] = useState<TableGroup[]>([])
  const [selectedTable, setSelectedTable] = useState<string | null>(null)
  const [search, setSearch] = useState('')
  const [scanning, setScanning] = useState(false)
  const [importResult, setImportResult] = useState<{ AppliedTables: number; AppliedColumns: number; Errors: string[] | null } | null>(null)
  const [suggestions, setSuggestions] = useState<string[][] | null>(null)
  const [suggesting, setSuggesting] = useState(false)
  const [newGroupOpen, setNewGroupOpen] = useState(false)
  const fileInputRef = useRef<HTMLInputElement>(null)

  const [error, setError] = useState<string | null>(null)
  const [scanned, setScanned] = useState(false)
  // The database on screen now: a slow scan of the previous one must not land here.
  const currentDb = useRef(databaseId)
  currentDb.current = databaseId
  const reason = (err: unknown) => (err instanceof Error && err.message ? err.message : t('login.genericError'))

  // Tables can only be edited once the saved settings of this same database are here:
  // two databases often have the same table names, and a mapping id belongs to one of them.
  const [mappingsDb, setMappingsDb] = useState('')
  const mappingsReady = mappingsDb !== '' && mappingsDb === databaseId

  async function refreshMappings(dbId: string) {
    try {
      const result = await mappingsApi.listTableMappings(dbId)
      if (currentDb.current !== dbId) return
      setMappings(result)
      setMappingsDb(dbId)
    } catch {
      if (currentDb.current === dbId) setError(t('common.loadFailed'))
    }
  }
  async function refreshGroups(dbId: string) {
    try {
      const result = await groupsApi.list(dbId)
      if (currentDb.current === dbId) setGroups(result)
    } catch {
      if (currentDb.current === dbId) setError(t('common.loadFailed'))
    }
  }

  useEffect(() => {
    if (!databaseId) return
    setTables([])
    setMappings([])
    setMappingsDb('')
    setGroups([])
    setSelectedTable(null)
    setSuggestions(null)
    setImportResult(null)
    setError(null)
    setScanned(false)
    refreshMappings(databaseId)
    refreshGroups(databaseId)
    // Reading the table list is quick and read-only, so nobody has to press Scan on every visit.
    if (isEditor) handleScan()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [databaseId, isEditor])

  async function handleScan() {
    if (!databaseId) return
    setScanning(true)
    setError(null)
    if (error && !mappingsReady) refreshMappings(databaseId) // they failed to load before: Scan tries again
    try {
      const result = await databasesApi.scanMetadata(databaseId)
      if (currentDb.current !== databaseId) return
      setTables(result ?? [])
      setScanned(true)
    } catch (err) {
      if (currentDb.current === databaseId) setError(t('schemaManager.scanFailed', { error: reason(err) }))
    } finally {
      if (currentDb.current === databaseId) setScanning(false)
    }
  }

  async function handleSuggestGroups() {
    if (!databaseId) return
    setSuggesting(true)
    try {
      const clusters = await groupsApi.suggest(databaseId)
      if (currentDb.current === databaseId) setSuggestions(clusters)
    } catch (err) {
      if (currentDb.current === databaseId) setError(t('schemaManager.suggestFailed', { error: reason(err) }))
    } finally {
      setSuggesting(false)
    }
  }

  const [pendingNewGroupCluster, setPendingNewGroupCluster] = useState<string[] | null>(null)
  const [groupPendingDelete, setGroupPendingDelete] = useState<TableGroup | null>(null)

  async function assignClusterToGroup(members: string[], groupId: string) {
    for (const raw of members) {
      const existing = mappings.find((m) => m.raw_table_name === raw)
      await mappingsApi.upsertTableMapping(databaseId, raw, {
        business_label: existing?.business_label ?? '',
        category_position: existing?.category_position ?? '',
        description: existing?.description ?? '',
        is_monitored: existing?.is_monitored ?? true,
        group_id: groupId,
      })
    }
    setSuggestions((prev) => prev?.filter((c) => c !== members) ?? null)
    refreshMappings(databaseId)
    refreshGroups(databaseId)
  }

  // "partial" clusters already have an existing group — no naming needed,
  // just add the remaining ungrouped members to it in one click.
  async function handleAddToExistingGroup(status: ClusterStatus) {
    if (!databaseId || !status.existingGroupId || !status.ungroupedMembers) return
    await assignClusterToGroup(status.ungroupedMembers, status.existingGroupId)
  }

  // "ungrouped" clusters need a name — open the in-app dialog instead of a
  // native window.prompt.
  async function handleCreateGroupFromCluster(name: string) {
    if (!databaseId || !pendingNewGroupCluster) return
    const members = pendingNewGroupCluster
    const { id: groupId } = await groupsApi.create(databaseId, name, `Auto-suggested from foreign keys linking ${members.length} tables.`)
    await assignClusterToGroup(members, groupId)
    setPendingNewGroupCluster(null)
  }

  async function handleConfirmDeleteGroup() {
    if (!groupPendingDelete) return
    try {
      await groupsApi.remove(groupPendingDelete.id)
    } catch (err) {
      setError(reason(err))
    }
    setGroupPendingDelete(null)
    refreshGroups(databaseId)
    refreshMappings(databaseId)
  }

  const mappingByTable = useMemo(() => {
    const m = new Map<string, TableMapping>()
    for (const tm of mappings) m.set(tm.raw_table_name, tm)
    return m
  }, [mappings])

  const groupsById = useMemo(() => {
    const m = new Map<string, TableGroup>()
    for (const g of groups) m.set(g.id, g)
    return m
  }, [groups])

  // Filter out clusters that are already fully grouped together — nothing
  // to suggest there — and classify the rest so the UI can offer the right
  // one-click action instead of always creating a new group.
  const classifiedSuggestions = useMemo(() => {
    if (!suggestions) return null
    return suggestions.map((c) => classifyCluster(c, mappingByTable, groupsById)).filter((s) => s.state !== 'complete')
  }, [suggestions, mappingByTable, groupsById])

  const filteredTables = useMemo(() => {
    const q = search.toLowerCase()
    return tables.filter((t) => `${t.SchemaName}.${t.TableName}`.toLowerCase().includes(q))
  }, [tables, search])

  const { byGroup, ungrouped } = useMemo(() => {
    const byGroup = new Map<string, TableMetadata[]>()
    const ungrouped: TableMetadata[] = []
    for (const t of filteredTables) {
      const groupId = mappingByTable.get(qualifiedName(t))?.group_id
      if (groupId) {
        if (!byGroup.has(groupId)) byGroup.set(groupId, [])
        byGroup.get(groupId)!.push(t)
      } else {
        ungrouped.push(t)
      }
    }
    return { byGroup, ungrouped }
  }, [filteredTables, mappingByTable])

  const selected = tables.find((t) => qualifiedName(t) === selectedTable) ?? null
  const selectedMapping = selected ? mappingByTable.get(qualifiedName(selected)) : undefined

  async function handleImport(file: File) {
    if (!databaseId) return
    setError(null)
    setImportResult(null)
    try {
      const result = await mappingsApi.importTemplate(databaseId, file)
      if (currentDb.current !== databaseId) return
      setImportResult(result)
      refreshMappings(databaseId)
    } catch (err) {
      if (currentDb.current === databaseId) setError(t('schemaManager.importFailed', { error: reason(err) }))
    }
  }

  return (
    <div>
      <PageHeader
        title={t('schemaManager.title')}
        description={t('schemaManager.description')}
        actions={
          <div className="flex items-center gap-2">
            <DatabaseSelect databases={databases} value={databaseId} onChange={setDatabaseId} />
            {isEditor && (
            <>
            <button
              onClick={handleScan}
              disabled={!databaseId || scanning}
              className="flex items-center gap-1.5 rounded-md border border-border px-3 py-1.5 text-sm font-medium text-foreground hover:bg-muted disabled:opacity-50"
            >
              <RefreshCw size={14} className={scanning ? 'animate-spin' : ''} /> {t('schemaManager.scan')}
            </button>
            <a
              href={databaseId ? mappingsApi.exportTemplateUrl(databaseId, 'xlsx') : undefined}
              className={cn(
                'flex items-center gap-1.5 rounded-md border border-border px-3 py-1.5 text-sm font-medium text-foreground hover:bg-muted',
                !databaseId && 'pointer-events-none opacity-50',
              )}
            >
              <Download size={14} /> {t('schemaManager.exportTemplate')}
            </a>
            <button
              onClick={() => fileInputRef.current?.click()}
              disabled={!databaseId}
              className="flex items-center gap-1.5 rounded-md border border-border px-3 py-1.5 text-sm font-medium text-foreground hover:bg-muted disabled:opacity-50"
            >
              <Upload size={14} /> {t('schemaManager.import')}
            </button>
            <input
              ref={fileInputRef}
              type="file"
              accept=".xlsx,.csv"
              hidden
              onChange={(e) => {
                const file = e.target.files?.[0]
                if (file) handleImport(file)
                e.target.value = ''
              }}
            />
            </>
            )}
          </div>
        }
      />

      {error && <p role="alert" className="mx-4 mt-4 break-words rounded-md bg-diff-delete-bg px-3 py-2 text-sm text-diff-delete md:mx-8">{error}</p>}

      {importResult && (
        <div role="status" className="mx-4 mt-4 rounded-md border border-border bg-card p-3 text-sm md:mx-8">
          <p className="font-medium text-foreground">
            {t('schemaManager.importedSummary', { tables: importResult.AppliedTables, columns: importResult.AppliedColumns })}
          </p>
          {importResult.Errors && importResult.Errors.length > 0 && (
            <ul className="mt-1.5 list-inside list-disc text-diff-delete">
              {importResult.Errors.map((e, i) => (
                <li key={i}>{e}</li>
              ))}
            </ul>
          )}
        </div>
      )}

      {!databasesLoading && databases.length === 0 ? (
        <div className="px-4 py-4 md:px-8 md:py-6">{databasesFailed ? <p role="alert" className="text-sm text-diff-delete">{t('common.loadFailed')}</p> : <NoDatabase />}</div>
      ) : !isEditor ? (
        mappingsReady && <ReadOnlyMappings mappings={mappings} />
      ) : (
      <div className="grid grid-cols-1 gap-0 px-4 py-4 md:grid-cols-[300px_1fr] md:px-8 md:py-6" style={{ minHeight: 400 }}>
        <div className="border-b border-border pb-4 md:border-b-0 md:border-r md:pb-0 md:pr-4">
          <div className="mb-3 flex items-center gap-2 rounded-md border border-border bg-background px-2.5 py-1.5 ring-primary/40 focus-within:ring-2">
            <Search size={14} className="text-muted-foreground" />
            <input
              value={search}
              onChange={(e) => setSearch(e.target.value)}
              placeholder={t('schemaManager.searchTables')}
              aria-label={t('schemaManager.searchTables')}
              className="w-full bg-transparent text-sm outline-none"
            />
          </div>

          <div className="mb-3 flex items-center gap-1.5">
            <button
              onClick={() => setNewGroupOpen((v) => !v)}
              disabled={!databaseId}
              className="flex flex-1 items-center justify-center gap-1.5 rounded-md border border-border px-2 py-1 text-xs font-medium text-foreground hover:bg-muted disabled:opacity-50"
            >
              <FolderPlus size={12} /> {t('schemaManager.newGroup')}
            </button>
            <button
              onClick={handleSuggestGroups}
              disabled={!databaseId || suggesting}
              title={t('schemaManager.suggestTooltip')}
              className="flex flex-1 items-center justify-center gap-1.5 rounded-md border border-border px-2 py-1 text-xs font-medium text-foreground hover:bg-muted disabled:opacity-50"
            >
              {suggesting ? <Loader2 size={12} className="animate-spin" /> : <Network size={12} />} {t('schemaManager.suggest')}
            </button>
          </div>

          {newGroupOpen && (
            <NewGroupForm
              databaseId={databaseId}
              onCreated={() => {
                setNewGroupOpen(false)
                refreshGroups(databaseId)
              }}
              onCancel={() => setNewGroupOpen(false)}
            />
          )}

          <UnlistedTables databaseId={databaseId} scanned={tables.map(qualifiedName)} mappings={mappings} onDone={() => refreshMappings(databaseId)} />

          {classifiedSuggestions && classifiedSuggestions.length > 0 && (
            <div className="mb-3 rounded-md border border-primary/30 bg-primary/5 p-2.5">
              <div className="mb-1.5 flex items-center justify-between">
                <span className="text-xs font-medium text-foreground">{t('schemaManager.suggestedGroups')}</span>
                <button onClick={() => setSuggestions(null)} aria-label={t('common.close')} className="text-muted-foreground hover:text-foreground">
                  <X size={12} />
                </button>
              </div>
              <ul className="space-y-1.5">
                {classifiedSuggestions.map((status) => (
                  <li key={status.cluster.join(',')} className="flex items-center justify-between gap-2 text-xs">
                    <span className="truncate text-muted-foreground" title={status.cluster.join(', ')}>
                      {status.cluster.map((c) => c.split('.').pop()).join(', ')}
                    </span>
                    {status.state === 'conflict' ? (
                      <span className="shrink-0 text-muted-foreground italic">{t('schemaManager.splitAcrossGroups')}</span>
                    ) : status.state === 'partial' ? (
                      <button
                        onClick={() => handleAddToExistingGroup(status)}
                        className="shrink-0 rounded border border-border px-1.5 py-0.5 font-medium text-primary hover:bg-muted"
                        title={t('schemaManager.addToGroup', { name: status.existingGroupName })}
                      >
                        {t('schemaManager.addToGroup', { name: status.existingGroupName })}
                      </button>
                    ) : (
                      <button
                        onClick={() => setPendingNewGroupCluster(status.cluster)}
                        className="shrink-0 rounded border border-border px-1.5 py-0.5 font-medium text-primary hover:bg-muted"
                      >
                        {t('schemaManager.group')}
                      </button>
                    )}
                  </li>
                ))}
              </ul>
            </div>
          )}
          {classifiedSuggestions && classifiedSuggestions.length === 0 && (
            <p className="mb-3 text-xs text-muted-foreground">
              {suggestions && suggestions.length > 0 ? t('schemaManager.everythingGrouped') : t('schemaManager.noForeignKeyTables')}
            </p>
          )}

          {mappingsReady && <WatchAll key={databaseId} databaseId={databaseId} tables={filteredTables.filter(canBeWatched).map(qualifiedName)} mappings={mappingByTable} onDone={() => refreshMappings(databaseId)} />}

          {tables.length === 0 || !mappingsReady ? (
            <p role="status" className="text-sm text-muted-foreground">
              {!databaseId ? t('schemaManager.selectDatabaseFirst') : scanning || (scanned && !mappingsReady && !error) ? t('schemaManager.scanning') : scanned && mappingsReady ? t('schemaManager.noTables') : t('schemaManager.clickScanToDiscover')}
            </p>
          ) : (
            // On a phone the list sits above the editor: keep it short enough to reach the form.
            <div className="max-h-72 space-y-3 overflow-y-auto md:max-h-none md:overflow-visible">
              {filteredTables.length === 0 && <p className="text-sm text-muted-foreground">{t('schemaManager.noMatch')}</p>}
              {groups.map((group) => {
                const members = byGroup.get(group.id) ?? []
                if (members.length === 0 && search) return null
                return (
                  <GroupSection
                    key={group.id}
                    group={group}
                    tables={members}
                    selectedTable={selectedTable}
                    mappingByTable={mappingByTable}
                    onSelect={setSelectedTable}
                    onRequestDelete={() => setGroupPendingDelete(group)}
                  />
                )
              })}

              {ungrouped.length > 0 && (
                <div>
                  {groups.length > 0 && (
                    <div className="mb-1 px-1 text-xs font-medium uppercase tracking-wide text-muted-foreground">{t('schemaManager.ungrouped')}</div>
                  )}
                  <ul className="space-y-0.5">
                    {ungrouped.map((t) => (
                      <TableListItem key={qualifiedName(t)} table={t} mapping={mappingByTable.get(qualifiedName(t))} selected={selectedTable === qualifiedName(t)} onSelect={setSelectedTable} />
                    ))}
                  </ul>
                </div>
              )}
            </div>
          )}
        </div>

        <div className="pt-4 md:pl-6 md:pt-0">
          {selected && databaseId ? (
            <TableMappingEditor
              key={`${databaseId}/${qualifiedName(selected)}`}
              databaseId={databaseId}
              table={selected}
              mapping={mappingByTable.get(qualifiedName(selected))}
              groups={groups}
              onSaved={() => refreshMappings(databaseId)}
            />
          ) : (
            <p className="text-sm text-muted-foreground">{t('schemaManager.selectTablePrompt')}</p>
          )}
          {selected && selectedMapping && (
            <ScanSettings
              key={selectedMapping.id}
              engine={databases.find((d) => d.id === databaseId)?.engine_type ?? ''}
              table={selected}
              mapping={selectedMapping}
              onSaved={() => refreshMappings(databaseId)}
            />
          )}
        </div>
      </div>
      )}

      <CreateGroupDialog
        open={pendingNewGroupCluster !== null}
        defaultName={pendingNewGroupCluster ? `${pendingNewGroupCluster[0].split('.').pop()} module` : ''}
        memberCount={pendingNewGroupCluster?.length ?? 0}
        onCreate={handleCreateGroupFromCluster}
        onCancel={() => setPendingNewGroupCluster(null)}
      />

      <ConfirmDialog
        open={groupPendingDelete !== null}
        title={t('schemaManager.deleteGroupTitle')}
        message={t('schemaManager.deleteGroupConfirm', { name: groupPendingDelete?.name })}
        confirmLabel={t('schemaManager.deleteGroupAction')}
        danger
        onConfirm={handleConfirmDeleteGroup}
        onCancel={() => setGroupPendingDelete(null)}
      />
    </div>
  )
}

// The server reads tables by name, and a dot of its own makes a name ambiguous: it refuses those.
function canBeWatched(t: TableMetadata) {
  return !`${t.SchemaName}${t.TableName}`.includes('.')
}

function qualifiedName(t: TableMetadata) {
  return t.SchemaName ? `${t.SchemaName}.${t.TableName}` : t.TableName
}

function TableListItem({
  table,
  mapping,
  selected,
  onSelect,
}: {
  table: TableMetadata
  mapping: TableMapping | undefined
  selected: boolean
  onSelect: (qname: string) => void
}) {
  const { t } = useTranslation()
  const qname = qualifiedName(table)
  return (
    <li>
      <button
        onClick={() => onSelect(qname)}
        aria-current={selected ? 'true' : undefined}
        className={cn(
          'w-full rounded-md px-2.5 py-1.5 text-left text-sm',
          selected ? 'bg-primary/10 font-medium text-primary' : 'text-foreground hover:bg-muted',
        )}
      >
        <div className="flex items-center justify-between gap-2">
          <span className="truncate">{table.TableName}</span>
          {mapping?.is_monitored && (
            <span className="flex shrink-0 items-center gap-1 text-xs font-medium text-primary">
              <Eye size={12} aria-hidden="true" /> {t('schemaManager.watched')}
            </span>
          )}
        </div>
        <div className="truncate text-xs text-muted-foreground">
          {mapping?.business_label || mapping?.category_position || t('schemaManager.categoryPlaceholder')}
        </div>
      </button>
    </li>
  )
}

function GroupSection({
  group,
  tables,
  selectedTable,
  mappingByTable,
  onSelect,
  onRequestDelete,
}: {
  group: TableGroup
  tables: TableMetadata[]
  selectedTable: string | null
  mappingByTable: Map<string, TableMapping>
  onSelect: (qname: string) => void
  onRequestDelete: () => void
}) {
  const { t } = useTranslation()
  return (
    <div>
      <div className="mb-1 flex items-center justify-between px-1">
        <div className="flex items-center gap-1.5 text-xs font-medium text-foreground">
          <Folder size={13} className="text-primary" />
          {group.name}
          <span className="text-muted-foreground">({tables.length})</span>
        </div>
        <button onClick={onRequestDelete} className="rounded-md p-1.5 text-muted-foreground hover:bg-muted hover:text-diff-delete" aria-label={`${t('schemaManager.deleteGroupTitle')} ${group.name}`} title={t('schemaManager.deleteGroupTitle')}>
          <Trash2 size={12} />
        </button>
      </div>
      <ul className="space-y-0.5">
        {tables.map((t) => (
          <TableListItem key={qualifiedName(t)} table={t} mapping={mappingByTable.get(qualifiedName(t))} selected={selectedTable === qualifiedName(t)} onSelect={onSelect} />
        ))}
        {tables.length === 0 && <li className="px-2.5 py-1 text-xs italic text-muted-foreground">{t('schemaManager.noTablesAssignedYet')}</li>}
      </ul>
    </div>
  )
}

function NewGroupForm({ databaseId, onCreated, onCancel }: { databaseId: string; onCreated: () => void; onCancel: () => void }) {
  const { t } = useTranslation()
  const [name, setName] = useState('')
  const [creating, setCreating] = useState(false)
  const [failed, setFailed] = useState(false)

  async function handleCreate() {
    if (!name.trim()) return
    setCreating(true)
    try {
      await groupsApi.create(databaseId, name.trim(), '')
      onCreated()
    } catch {
      setFailed(true)
    } finally {
      setCreating(false)
    }
  }

  return (
    <div className="mb-3">
    <div className="flex items-center gap-1.5">
      <input
        autoFocus
        value={name}
        onChange={(e) => setName(e.target.value)}
        onKeyDown={(e) => e.key === 'Enter' && handleCreate()}
        placeholder={t('schemaManager.groupNamePlaceholder')}
        aria-label={t('schemaManager.groupNamePlaceholder')}
        className="flex-1 rounded-md border border-border bg-background px-2 py-1 text-xs outline-none ring-primary/40 focus:ring-2"
      />
      <button onClick={handleCreate} disabled={creating} className="rounded-md bg-primary px-2 py-1 text-xs font-medium text-primary-foreground hover:opacity-90 disabled:opacity-50">
        {t('common.add')}
      </button>
      <button onClick={onCancel} aria-label={t('common.cancel')} title={t('common.cancel')} className="text-muted-foreground hover:text-foreground">
        <X size={14} />
      </button>
    </div>
    {failed && <p role="alert" className="mt-1 text-xs text-diff-delete">{t('schemaManager.saveFailed')}</p>}
    </div>
  )
}

function TableMappingEditor({
  databaseId,
  table,
  mapping,
  groups,
  onSaved,
}: {
  databaseId: string
  table: TableMetadata
  mapping: TableMapping | undefined
  groups: TableGroup[]
  onSaved: () => void
}) {
  const { t, i18n } = useTranslation()
  const qname = qualifiedName(table)
  const [businessLabel, setBusinessLabel] = useState(mapping?.business_label ?? '')
  const [category, setCategory] = useState(mapping?.category_position ?? '')
  const [description, setDescription] = useState(mapping?.description ?? '')
  const [isMonitored, setIsMonitored] = useState(mapping?.is_monitored ?? true)
  const [groupId, setGroupId] = useState<string>(mapping?.group_id ?? '')
  const [columns, setColumns] = useState<ColumnMapping[]>([])
  const [saving, setSaving] = useState(false)
  const [status, setStatus] = useState<'saved' | 'failed' | 'tickFailed' | null>(null)
  const [isAIGenerated, setIsAIGenerated] = useState(mapping?.is_ai_generated ?? false)
  const [profiling, setProfiling] = useState(false)
  const [profileError, setProfileError] = useState<string | null>(null)

  useEffect(() => {
    setBusinessLabel(mapping?.business_label ?? '')
    setCategory(mapping?.category_position ?? '')
    setDescription(mapping?.description ?? '')
    setIsMonitored(mapping?.is_monitored ?? true)
    setIsAIGenerated(mapping?.is_ai_generated ?? false)
    setGroupId(mapping?.group_id ?? '')

    // Always seed from the live column list so every column is editable —
    // listColumnMappings only returns columns that already have a saved
    // mapping row, which on a freshly-saved table is none of them yet.
    const defaults = table.Columns.map((c) => ({ id: '', raw_column_name: c.ColumnName, business_label: '', is_monitored: true }))
    let alive = true
    if (mapping) {
      mappingsApi.listColumnMappings(mapping.id).then((saved) => {
        if (!alive) return
        const savedByName = new Map(saved.map((c) => [c.raw_column_name, c]))
        setColumns(defaults.map((d) => savedByName.get(d.raw_column_name) ?? d))
      })
    } else {
      setColumns(defaults)
    }
    return () => {
      alive = false
    }
  }, [mapping, table])

  async function handleSave() {
    setSaving(true)
    setStatus(null)
    try {
      await mappingsApi.upsertTableMapping(databaseId, qname, {
        business_label: businessLabel,
        category_position: category,
        description,
        is_monitored: isMonitored,
        is_ai_generated: isAIGenerated,
        group_id: groupId || null,
      })
      for (const col of columns) if (unsavedColumns.current.has(col.raw_column_name)) await saveColumn(col)
      setStatus('saved')
      onSaved()
    } catch {
      setStatus('failed')
    } finally {
      setSaving(false)
    }
  }

  async function handleAutoProfile() {
    setProfiling(true)
    setProfileError(null)
    try {
      const suggestion = await aiApi.autoProfile(databaseId, qname, i18n.language)
      setBusinessLabel(suggestion.business_label)
      setCategory(suggestion.category_position)
      setDescription(suggestion.description)
      setIsAIGenerated(true)
    } catch (err) {
      setProfileError(err instanceof ApiError ? err.message : t('schemaManager.autoProfileFailed'))
    } finally {
      setProfiling(false)
    }
  }

  // Labels whose save failed: the text stays, and "Save changes" sends it again.
  const unsavedColumns = useRef(new Set<string>())

  async function saveColumn(col: ColumnMapping) {
    if (!mapping) return
    await mappingsApi.upsertColumnMapping(mapping.id, col.raw_column_name, {
      business_label: col.business_label,
      is_monitored: col.is_monitored,
    })
    unsavedColumns.current.delete(col.raw_column_name)
  }

  async function handleColumnLabel(col: ColumnMapping) {
    setStatus(null)
    try {
      await saveColumn(col)
    } catch {
      unsavedColumns.current.add(col.raw_column_name)
      setStatus('failed')
    }
  }

  async function handleColumnTick(col: ColumnMapping, monitored: boolean) {
    const show = (value: boolean) => setColumns((cs) => cs.map((c) => (c.raw_column_name === col.raw_column_name ? { ...c, is_monitored: value } : c)))
    setStatus(null)
    show(monitored)
    try {
      await saveColumn({ ...col, is_monitored: monitored })
    } catch {
      show(!monitored) // the box always shows what the server has
      setStatus('tickFailed')
    }
  }

  return (
    <div>
      <div className="mb-4 flex flex-wrap items-center justify-between gap-2">
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          <h2 className="min-w-0 break-all text-sm font-semibold text-foreground">{qname}</h2>
          {mapping && !mapping.is_monitored && <span className="rounded bg-muted px-1.5 py-0.5 text-xs text-muted-foreground">{t('schemaManager.notWatched')}</span>}
          {isAIGenerated && (
            <span className="flex items-center gap-1 rounded bg-primary/10 px-1.5 py-0.5 text-xs font-medium text-primary">
              <Sparkles size={11} /> {t('schemaManager.aiGenerated')}
            </span>
          )}
        </div>
        <button
          onClick={handleAutoProfile}
          disabled={profiling}
          className="flex items-center gap-1.5 rounded-md border border-border px-2.5 py-1 text-xs font-medium text-foreground hover:bg-muted disabled:opacity-50"
        >
          {profiling ? <Loader2 size={12} className="animate-spin" /> : <Sparkles size={12} />}
          {t('schemaManager.autoProfileWithAI')}
        </button>
      </div>
      {profileError && <p role="alert" className="mb-3 rounded-md bg-diff-delete-bg px-3 py-2 text-xs text-diff-delete">{profileError}</p>}

      <div className="mb-5 grid grid-cols-1 sm:grid-cols-2 gap-4">
        <Field label={t('schemaManager.businessLabel')}>
          <input
            value={businessLabel}
            onChange={(e) => {
              setBusinessLabel(e.target.value)
              setIsAIGenerated(false)
            }}
            className={inputClass}
          />
        </Field>
        <Field label={t('schemaManager.category')}>
          <input value={category} onChange={(e) => setCategory(e.target.value)} className={inputClass} placeholder={t('schemaManager.categoryPlaceholder')} />
        </Field>
        <Field label={t('schemaManager.groupField')}>
          <select value={groupId} onChange={(e) => setGroupId(e.target.value)} className={inputClass}>
            <option value="">{t('schemaManager.noGroup')}</option>
            {groups.map((g) => (
              <option key={g.id} value={g.id}>
                {g.name}
              </option>
            ))}
          </select>
        </Field>
        <div className="flex items-center gap-2">
          <input type="checkbox" id="monitored" checked={isMonitored} onChange={(e) => setIsMonitored(e.target.checked)} />
          <label htmlFor="monitored" className="text-sm text-foreground">
            {t('schemaManager.monitoredLabel')}
          </label>
        </div>
        <Field label={t('schemaManager.descriptionField')} full>
          <input value={description} onChange={(e) => setDescription(e.target.value)} className={inputClass} />
        </Field>
      </div>

      <div className="mb-6 flex flex-wrap items-center gap-3">
        <button
          onClick={handleSave}
          disabled={saving}
          className={cn('rounded-md bg-primary px-3 py-1.5 text-sm font-medium text-primary-foreground', saving ? 'opacity-60' : 'hover:opacity-90')}
        >
          {saving ? t('common.saving') : !mapping && isMonitored ? t('schemaManager.startWatching') : t('schemaManager.saveChanges')}
        </button>
        {status === 'saved' && (
          <span role="status" className="flex items-center gap-1.5 text-sm text-diff-insert">
            <CheckCircle2 size={14} aria-hidden="true" /> {isMonitored ? t('schemaManager.savedNow') : t('schemaManager.savedNotMonitored')}
          </span>
        )}
        {(status === 'failed' || status === 'tickFailed') && <span role="alert" className="text-sm text-diff-delete">{t(status === 'failed' ? 'schemaManager.saveFailed' : 'schemaManager.tickFailed')}</span>}
      </div>

      <h3 className="mb-2 text-sm font-medium text-foreground">{t('schemaManager.columnMappings')}</h3>
      <div className="overflow-hidden rounded-md border border-border">
        <div className="overflow-x-auto">
        <table className="w-full text-sm">
          <thead className="bg-muted text-left text-xs uppercase tracking-wide text-muted-foreground">
            <tr>
              <th className="px-3 py-2 font-medium">{t('schemaManager.column')}</th>
              <th className="px-3 py-2 font-medium">{t('schemaManager.businessLabel')}</th>
              <th className="px-3 py-2 font-medium">{t('schemaManager.monitored')}</th>
            </tr>
          </thead>
          <tbody>
            {columns.map((col, i) => (
              <tr key={col.raw_column_name} className="border-t border-border">
                <td className="px-3 py-1.5 font-mono text-xs text-foreground">{col.raw_column_name}</td>
                <td className="px-3 py-1.5">
                  <input
                    aria-label={t('schemaManager.columnLabelFor', { column: col.raw_column_name })}
                    disabled={!mapping}
                    value={col.business_label}
                    onChange={(e) => {
                      const next = [...columns]
                      next[i] = { ...col, business_label: e.target.value }
                      setColumns(next)
                    }}
                    onBlur={() => mapping && handleColumnLabel(col)}
                    className="w-full min-w-32 rounded border border-border/60 bg-transparent px-1.5 py-0.5 text-sm outline-none focus:border-border focus:bg-background"
                  />
                </td>
                <td className="px-3 py-1.5">
                  <input
                    type="checkbox"
                    aria-label={t('schemaManager.columnMonitoredFor', { column: col.raw_column_name })}
                    disabled={!mapping}
                    checked={col.is_monitored}
                    onChange={(e) => handleColumnTick(col, e.target.checked)}
                  />
                </td>
              </tr>
            ))}
          </tbody>
        </table>
</div>
      </div>
      <p className="mt-2 text-xs text-muted-foreground">{t('tableScan.columnTickHint')}</p>
      {!mapping && <p className="mt-2 text-xs text-muted-foreground">{t('schemaManager.saveFirstHint')}</p>}
    </div>
  )
}

const inputClass = 'w-full rounded-md border border-border bg-background px-3 py-1.5 text-sm text-foreground outline-none ring-primary/40 focus:ring-2'

function Field({ label, children, full }: { label: string; children: ReactElement<{ id?: string }>; full?: boolean }) {
  const id = useId()
  return (
    <div className={full ? 'sm:col-span-2' : undefined}>
      <label htmlFor={id} className="mb-1.5 block text-xs font-medium text-muted-foreground">{label}</label>
      {cloneElement(children, { id })}
    </div>
  )
}

// Viewers may read the mapping but the server refuses them every change and
// the live table scan, so they get the list instead of buttons that fail.
function ReadOnlyMappings({ mappings }: { mappings: TableMapping[] }) {
  const { t } = useTranslation()
  return (
    <div className="px-4 py-4 md:px-8 md:py-6">
      <p className="mb-4 text-sm text-muted-foreground">{t('common.needsEditor')}</p>
      {mappings.length === 0 ? (
        <p className="text-sm text-muted-foreground">{t('schemaManager.viewerEmpty')}</p>
      ) : (
        <div className="overflow-x-auto rounded-md border border-border">
          <table className="w-full text-sm">
            <thead className="bg-muted text-left text-xs uppercase tracking-wide text-muted-foreground">
              <tr>
                <th className="px-4 py-2.5 font-medium">{t('schemaManager.table')}</th>
                <th className="px-4 py-2.5 font-medium">{t('schemaManager.businessLabel')}</th>
                <th className="px-4 py-2.5 font-medium">{t('schemaManager.category')}</th>
                <th className="px-4 py-2.5 font-medium">{t('schemaManager.monitored')}</th>
              </tr>
            </thead>
            <tbody>
              {mappings.map((m) => (
                <tr key={m.id} className="border-t border-border">
                  <td className="px-4 py-2.5 font-medium text-foreground">{m.raw_table_name}</td>
                  <td className="px-4 py-2.5 text-muted-foreground">{m.business_label || '—'}</td>
                  <td className="px-4 py-2.5 text-muted-foreground">{m.category_position || '—'}</td>
                  <td className="px-4 py-2.5 text-muted-foreground">{m.is_monitored ? t('schemaManager.watched') : t('schemaManager.notWatched')}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div>
  )
}
