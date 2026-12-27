// SPDX-License-Identifier: AGPL-3.0-only

package mysql

import (
	"testing"
)

func TestVersionRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		file string
		pos  uint32
	}{{"binlog.000001", 4}, {"binlog.000042", 4997711}, {"mysql-bin.123456", 0xFFFFFFFF}, {"b.000000", 0}} {
		v, err := encodeVersion(tc.file, tc.pos)
		if err != nil {
			t.Fatal(err)
		}
		got, err := decodeVersion(v, tc.file)
		if err != nil || got.file != tc.file || got.pos != tc.pos {
			t.Errorf("%s:%d -> %d -> %+v (%v)", tc.file, tc.pos, v, got, err)
		}
	}
	// the file number dominates the position, so versions order like (file, position)
	a, _ := encodeVersion("binlog.000002", 4)
	b, _ := encodeVersion("binlog.000001", 0xFFFFFFFF)
	if a <= b {
		t.Error("a later file must order after any position in an earlier one")
	}
	// the zero padding is taken from the server's own file name
	got, _ := decodeVersion(int64(7)<<32|100, "binlog.000123")
	if got.file != "binlog.000007" || got.pos != 100 {
		t.Errorf("%+v", got)
	}
	for _, bad := range []string{"", "binlog", "binlog.", "binlog.abc"} {
		if _, err := encodeVersion(bad, 1); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestKeyFromRowUnsignedAndText(t *testing.T) {
	pks := []pkColumn{{name: "id", index: 0, bits: 32}, {name: "code", index: 1, text: true}}
	vals, err := keyFromRow([]interface{}{int32(7), []byte("A-1")}, pks)
	if err != nil || vals[0] != int64(7) || vals[1] != "A-1" {
		t.Fatalf("%v %v", vals, err)
	}
	if _, err := keyFromRow([]interface{}{int32(7)}, pks); err == nil {
		t.Fatal("a missing key column was accepted")
	}
	if _, err := keyFromRow([]interface{}{nil, "x"}, pks); err == nil {
		t.Fatal("a NULL key was accepted")
	}
	// an unsigned column arrives as signed: 4294967295 as int32 is -1
	u := []pkColumn{{name: "id", index: 0, bits: 32, unsigned: true}}
	if v, _ := keyFromRow([]interface{}{int32(-1)}, u); v[0] != int64(4294967295) {
		t.Errorf("unsigned int: %v", v)
	}
	tiny := []pkColumn{{name: "id", index: 0, bits: 8, unsigned: true}}
	if v, _ := keyFromRow([]interface{}{int8(-1)}, tiny); v[0] != int64(255) {
		t.Errorf("unsigned tinyint: %v", v)
	}
	big := []pkColumn{{name: "id", index: 0, bits: 64, unsigned: true}}
	if v, _ := keyFromRow([]interface{}{int64(-1)}, big); v[0] != uint64(18446744073709551615) {
		t.Errorf("unsigned bigint: %v", v)
	}
	if v, _ := keyFromRow([]interface{}{int64(5)}, big); v[0] != int64(5) {
		t.Errorf("small unsigned bigint: %v", v)
	}
	if _, err := keyFromRow([]interface{}{3.5}, []pkColumn{{name: "id", index: 0, bits: 32}}); err == nil {
		t.Error("a float key was accepted")
	}
}

func TestTransactionControlStatementsAreNotMistakenForDDL(t *testing.T) {
	for _, q := range []string{"BEGIN", "begin", "COMMIT", "ROLLBACK", "SAVEPOINT x", "XA START 'a'", "FLUSH LOGS", "SET @x = 1"} {
		if !txControl.MatchString(q) {
			t.Errorf("%q not recognised as transaction control", q)
		}
	}
	for _, q := range []string{"ALTER TABLE loans ADD c int", "TRUNCATE TABLE loans", "INSERT INTO loans VALUES (1)", "DROP TABLE loans"} {
		if txControl.MatchString(q) {
			t.Errorf("%q wrongly treated as transaction control", q)
		}
	}
}
