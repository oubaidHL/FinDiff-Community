// SPDX-License-Identifier: AGPL-3.0-only

package dumps

import (
	"context"
	"errors"
	"fmt"
	"hash/maphash"
	"slices"
	"strings"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/adapters/common"
)

// maxExportKeys bounds the memory of the check below: 8 bytes per row, so 160 MB for the largest table.
var maxExportKeys = 20_000_000

var keySeed = maphash.MakeSeed()

// readWhole gives emit every row of a table with a key. It reads in pages and then counts, because a
// page skips rows without any error if the database sorts a kind of key by another rule than it
// compares it. If rows are missing, or the key cannot be used for pages, the table is read once more
// with a single query, and emit gets the rows whose key it did not have yet. If that is not possible
// the export fails.
//
// Several rows can have the same key: empty keys in SQLite, or a PostgreSQL table that others inherit
// from. If the second read has more rows of a key than the pages gave, nothing tells which of them is
// missing, and the export fails. As long as it has no more of them, nothing is missing. (Counting
// again after the second read would not do: a table that is being written to has another number.)
func readWhole(ctx context.Context, j *jobCtx, a adapters.DBAdapter, table string, pk []string, emit func([]map[string]interface{}) error) error {
	source, canCheck := a.(adapters.WholeReader)
	var before, emitted int64
	if canCheck {
		var err error
		if before, err = source.CountRows(ctx, table); err != nil {
			return err
		}
	}
	keyOf := func(row map[string]interface{}) uint64 {
		key := make(map[string]interface{}, len(pk))
		for _, k := range pk {
			key[k] = lookup(row, k)
		}
		return maphash.String(keySeed, common.RowKey(pk, key))
	}
	var keys []uint64 // of the rows that were read, while there are not too many
	take := func(rows []map[string]interface{}) error {
		if canCheck && emitted+int64(len(rows)) <= int64(maxExportKeys) {
			for _, r := range rows {
				keys = append(keys, keyOf(r))
			}
		}
		emitted += int64(len(rows))
		return emit(rows)
	}

	noPages := false
	var after map[string]interface{}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		page, err := a.FetchTableRowsPage(ctx, table, pk, after, exportPageSize)
		if noPages = canCheck && errors.Is(err, common.ErrKeyNotPageable); noPages {
			break
		}
		if err != nil {
			return err
		}
		if len(page) == 0 {
			break
		}
		if err := take(page); err != nil {
			return err
		}
		if canCheck && emitted > 2*before+2*exportPageSize {
			return fmt.Errorf("the database gives the same rows again and again (%d were read, the table has %d)", emitted, before)
		}
		last := page[len(page)-1]
		after = make(map[string]interface{}, len(pk))
		for _, k := range pk {
			after[k] = lookup(last, k)
		}
		if len(page) < exportPageSize {
			break
		}
	}
	if !canCheck {
		return nil
	}

	now, err := source.CountRows(ctx, table)
	if err != nil {
		return err
	}
	atLeast, read := min(before, now), emitted
	complete := int64(len(keys)) == emitted
	if complete {
		slices.Sort(keys)
		read = 0 // different keys
		for i := range keys {
			if i == 0 || keys[i] != keys[i-1] {
				read++
			}
		}
	}
	if !noPages && read >= atLeast && read == emitted {
		return nil
	}
	if !complete {
		return fmt.Errorf("only %d of the %d rows could be read, so no dump was made", read, atLeast)
	}
	paged, metAgain := emitted, make([]bool, len(keys))
	sameKey := fmt.Errorf("several rows have the same key (%s), and not all of them could be read, so no dump was made", strings.Join(pk, ", "))
	err = source.EachRow(ctx, table, exportPageSize, func(rows []map[string]interface{}) error {
		var unread []map[string]interface{}
		for _, r := range rows {
			key := keyOf(r)
			i, had := slices.BinarySearch(keys, key)
			if !had {
				unread = append(unread, r)
				continue
			}
			for i < len(keys) && keys[i] == key && metAgain[i] {
				i++
			}
			if i == len(keys) || keys[i] != key {
				return sameKey
			}
			metAgain[i] = true
		}
		emitted += int64(len(unread))
		return emit(unread)
	})
	if errors.Is(err, sameKey) {
		return err
	}
	if err != nil {
		return fmt.Errorf("only %d of the %d rows could be read, so no dump was made: %w", read, atLeast, err)
	}
	if found := emitted - paged; !noPages && found > 0 {
		j.logf("warn", "%s: reading this table page by page gave only %d of its %d rows. It was read once more in one go and the other %d row(s) were added, so the dump is complete.", table, read, atLeast, found)
	}
	return nil
}
