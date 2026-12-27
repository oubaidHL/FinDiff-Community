// SPDX-License-Identifier: AGPL-3.0-only

package report

import (
	"bytes"
	"compress/zlib"
	"context"
	"io"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/networkini/findiff/backend/internal/store"
)

func TestTruncateKeepsWholeCharacters(t *testing.T) {
	got := truncate("Taux d'intérêt préférentiel", 14)
	if !utf8.ValidString(got) || got != "Taux d'inté..." {
		t.Errorf("%q", got)
	}
	if got := truncate("éééé", 4); got != "éééé" {
		t.Errorf("%q", got)
	}
}

func TestRowKeyShowsEmptyValues(t *testing.T) {
	if got := formatRowKey("pk:\x00NULL\x00\x1f7\x1f"); got != "NULL, 7" {
		t.Errorf("%q", got)
	}
}

func TestAccentsInThePDF(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	db, _ := st.CreateMonitoredDatabase(ctx, store.MonitoredDatabase{Name: "Dépôts", EngineType: "sqlite", ConnectionStringEncrypted: "x"})
	if _, err := st.UpsertTableMapping(ctx, store.TableMapping{DatabaseID: db, RawTableName: "prêts", BusinessLabel: "Prêts à taux zéro"}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if err := st.InsertDiffEvent(ctx, &store.DiffEvent{DatabaseID: db, TableName: "prêts", ChangeType: "INSERT", RowPrimaryKey: "pk:été\x1f", DetectedAt: now}); err != nil {
		t.Fatal(err)
	}
	pdf, err := GenerateComplianceReport(ctx, st, ComplianceReportParams{DatabaseID: db, From: now.Add(-time.Hour), To: now.Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	var text []byte
	for _, part := range bytes.Split(pdf, []byte("stream\n"))[1:] {
		if r, err := zlib.NewReader(bytes.NewReader(part)); err == nil {
			b, _ := io.ReadAll(r)
			text = append(text, b...)
		}
	}
	// the built-in fonts take one byte per letter
	for _, want := range []string{"D\xe9p\xf4ts", "(pr\xeats)", "(Pr\xeats \xe0 taux z\xe9ro)", "(\xe9t\xe9)"} {
		if !bytes.Contains(text, []byte(want)) {
			t.Errorf("%q is not in the report", want)
		}
	}
}
