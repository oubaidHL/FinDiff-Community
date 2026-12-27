// SPDX-License-Identifier: AGPL-3.0-only

package readonly

import "testing"

func TestCheckAllowsPlainSelect(t *testing.T) {
	if err := Check("SELECT * FROM accounts"); err != nil {
		t.Fatalf("expected plain SELECT to pass, got %v", err)
	}
}

func TestCheckAllowsWithCte(t *testing.T) {
	if err := Check("WITH x AS (SELECT 1) SELECT * FROM x"); err != nil {
		t.Fatalf("expected WITH CTE to pass, got %v", err)
	}
}

func TestCheckRejectsWrites(t *testing.T) {
	cases := []string{
		"INSERT INTO accounts VALUES (1)",
		"UPDATE accounts SET balance = 0",
		"DELETE FROM accounts",
		"DROP TABLE accounts",
		"TRUNCATE TABLE accounts",
		"CREATE TABLE x (id INT)",
		"ALTER TABLE accounts ADD COLUMN x INT",
		"GRANT SELECT ON accounts TO public",
		"EXEC sp_configure",
		"MERGE INTO accounts USING staging ON accounts.id = staging.id",
	}
	for _, stmt := range cases {
		if err := Check(stmt); err == nil {
			t.Errorf("expected %q to be rejected", stmt)
		}
	}
}

func TestCheckRejectsCommentSmuggling(t *testing.T) {
	cases := []string{
		"SELECT * FROM accounts; -- \nDROP TABLE accounts",
		"SELECT * FROM accounts /* */; DROP TABLE accounts",
		"-- comment\nINSERT INTO accounts VALUES (1)",
		"SELECT * FROM accounts WHERE 1=1; DELETE FROM accounts",
	}
	for _, stmt := range cases {
		if err := Check(stmt); err == nil {
			t.Errorf("expected comment/multi-statement smuggling to be rejected: %q", stmt)
		}
	}
}

func TestCheckRejectsSelectInto(t *testing.T) {
	if err := Check("SELECT * INTO OUTFILE '/tmp/x.csv' FROM accounts"); err == nil {
		t.Fatal("expected SELECT ... INTO OUTFILE to be rejected")
	}
}

func TestCheckRejectsNonSelectLeading(t *testing.T) {
	if err := Check("   "); err == nil {
		t.Fatal("expected empty statement to be rejected")
	}
	if err := Check("EXPLAIN SELECT * FROM accounts"); err == nil {
		t.Fatal("expected non-SELECT-leading statement to be rejected")
	}
}

func TestCheckAllowsNamesThatAreSQLWords(t *testing.T) {
	for _, stmt := range []string{
		`SELECT * FROM "update"`,
		`SELECT * FROM "public"."delete" ORDER BY "create" LIMIT 5000`,
		"SELECT * FROM `shop`.`replace` WHERE (`call` > ?) ORDER BY `call` LIMIT 5000",
		`SELECT count(*) FROM [dbo].[merge] t WHERE t.[drop] IS NULL`,
		`SELECT *, +"insert" AS "findiff:text:insert" FROM "grant"`,
		`SELECT * FROM "mise à jour -- update"`,
		`SELECT * FROM "stock into"`,
	} {
		if err := Check(stmt); err != nil {
			t.Errorf("%s: %v", stmt, err)
		}
	}
}

func TestQuotedNamesCannotHideAWrite(t *testing.T) {
	for _, stmt := range []string{
		`SELECT * FROM "a"; DROP TABLE "b"`,
		`SELECT * FROM "update"; UPDATE "update" SET "a" = 1`,
		`SELECT * FROM "a--b"; DROP TABLE x`,
		`WITH x AS (DELETE FROM "a" RETURNING *) SELECT * FROM x`,
		`WITH "x" AS (UPDATE "a" SET "b" = 1 RETURNING *) SELECT * FROM "x"`,
		`"SELECT" 1`,
		`DELETE FROM "select"`,
		// the quote signs are data here, and the write is between them
		`SELECT '"'; DELETE FROM t; SELECT '"'`,
		`SELECT $$"$$ ; DELETE FROM t ; SELECT $$"$$`,
		`WITH x AS (SELECT '"'), y AS (DELETE FROM t RETURNING *) SELECT '"'`,
		"SELECT '`' INTO OUTFILE '/tmp/x' FROM t WHERE '`' = ''",
		`SELECT /* " */ 1; DROP TABLE t /* " */`,
		`SELECT a[1]; DROP TABLE t; SELECT a[1]`,
		`SELECT '[' ; DROP TABLE t ; SELECT ']'`,
		`SELECT * FROM t" ; DROP TABLE t ; SELECT "`,
		// comment signs inside a text hide nothing, and MySQL runs what is in /*! */
		`SELECT '--'; DELETE FROM t`,
		`SELECT '--'; TABLE t`,
		`SELECT '/*'; DELETE FROM t; SELECT '*/'`,
		`SELECT 1 /*! INTO OUTFILE '/tmp/x' */`,
		// SQL Server needs no semicolon between two statements
		`SELECT 1 SHUTDOWN`,
		`SELECT 1 SHUTDOWN WITH NOWAIT`,
		`SELECT 1 KILL 57`,
		`SELECT 1 BACKUP DATABASE x TO DISK = 'x'`,
		`SELECT 1 DBCC FREEPROCCACHE`,
		// a table made by SELECT ... INTO is a write too
		`SELECT * INTO copy_of_accounts FROM accounts`,
		`SELECT * INTO "copy" FROM "accounts"`,
	} {
		if err := Check(stmt); err == nil {
			t.Errorf("not refused: %s", stmt)
		}
	}
}
