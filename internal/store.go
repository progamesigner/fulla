package fulla

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	. "github.com/go-jet/jet/v2/postgres"
	"github.com/jackc/pgx/v5/pgconn"

	. "github.com/progamesigner/fulla/internal/db/fulla/public/table"
)

//go:generate go tool jet -source=postgres -dsn=$DATABASE_URL -tables=item,version -skip-model -path=db

var conflict = errors.New("version conflict")

type version struct {
	id, number int64
	sealed     string
}

func (v version) tag() string { return fmt.Sprintf(`"%d-%d"`, v.id, v.number) }

func active(tenant string) BoolExpression {
	return Item.Tenant.EQ(String(tenant)).AND(Item.RemovedAt.IS_NULL())
}

func list(ctx context.Context, db *sql.DB, tenant string) ([]string, error) {
	query, args := SELECT(Item.Name).FROM(Item).WHERE(active(tenant)).ORDER_BY(Item.Name.ASC()).Sql()
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	return names, rows.Err()
}

func get(ctx context.Context, db *sql.DB, tenant, name string) (version, error) {
	var v version
	query, args := SELECT(Item.ID, Version.Number, Version.Sealed).
		FROM(Item.INNER_JOIN(Version, Item.ID.EQ(Version.ItemID))).
		WHERE(active(tenant).AND(Item.Name.EQ(String(name)))).
		ORDER_BY(Version.Number.DESC()).LIMIT(1).Sql()
	err := db.QueryRowContext(ctx, query, args...).Scan(&v.id, &v.number, &v.sealed)
	return v, err
}

func write(ctx context.Context, db *sql.DB, m machine, name, tag, sealed string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var v version
	if tag == `"0"` && sealed != "" {
		query, args := Item.INSERT(Item.Tenant, Item.Name).VALUES(m.Tenant, name).RETURNING(Item.ID).Sql()
		err = tx.QueryRowContext(ctx, query, args...).Scan(&v.id)
		var pg *pgconn.PgError
		if errors.As(err, &pg) && pg.Code == "23505" {
			return conflict
		}
		if err != nil {
			return err
		}
	} else {
		query, args := SELECT(Item.ID).FROM(Item).WHERE(active(m.Tenant).AND(Item.Name.EQ(String(name)))).FOR(UPDATE()).Sql()
		err = tx.QueryRowContext(ctx, query, args...).Scan(&v.id)
		if errors.Is(err, sql.ErrNoRows) {
			return conflict
		}
		if err != nil {
			return err
		}
		// Read the latest committed version after acquiring the item lock.
		query, args = SELECT(Version.Number).FROM(Version).WHERE(Version.ItemID.EQ(Int(v.id))).ORDER_BY(Version.Number.DESC()).LIMIT(1).Sql()
		if err = tx.QueryRowContext(ctx, query, args...).Scan(&v.number); err != nil {
			return err
		}
		if tag != v.tag() {
			return conflict
		}
	}
	if sealed == "" {
		_, err = Item.UPDATE(Item.RemovedAt).SET(NOW()).WHERE(Item.ID.EQ(Int(v.id))).ExecContext(ctx, tx)
	} else {
		_, err = Version.INSERT(Version.ItemID, Version.Number, Version.Sealed, Version.Writer).VALUES(v.id, v.number+1, sealed, m.Sub).ExecContext(ctx, tx)
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}
