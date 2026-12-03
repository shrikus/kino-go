package kinodb

// layout (step 25): what KinoDB kept as JSON — the sources' cards (title_src.data, gzipped) — dropped with its column:
// the cards are the master's, taken again as their titles open (step 28: in the master's own format).

import (
	"context"
	"database/sql"
)

func layout(ctx context.Context, conn *sql.Conn) error {
	if !hasColumn(ctx, conn, "title_src", "data") {
		return nil
	}
	if _, err := conn.ExecContext(ctx, `DELETE FROM title_src WHERE length(data) > 0`); err != nil {
		return err
	}
	_, err := conn.ExecContext(ctx, `ALTER TABLE title_src DROP COLUMN data`)
	return err
}

func hasColumn(ctx context.Context, conn *sql.Conn, table, col string) bool {
	var n int
	conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info(?) WHERE name = ?`, table, col).Scan(&n)
	return n > 0
}
