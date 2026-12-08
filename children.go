package finder

import (
	"context"
	"encoding/json"
	"sort"
	"strings"

	"github.com/Masterminds/squirrel"
)

// ChildJoin is a join with bound arguments.
type ChildJoin struct {
	Clause string
	Args   []any
}

// Child describes a list of rows that hang off a parent row, loaded for a
// whole page of parents with one query.
type Child struct {
	// Table is the child table, e.g. "loyalty_post_branches".
	Table string
	// Key is the column of Table holding the parent id, e.g. "post_id".
	Key string
	// Joins are extra joins on the child table, e.g.
	// "branches b ON b.id = loyalty_post_branches.branch_id".
	Joins []string
	// LeftJoins are extra left joins on the child table, same shape as Joins.
	LeftJoins []string
	// LeftJoinArgs are left joins whose condition has bound arguments.
	LeftJoinArgs []ChildJoin
	// GroupBys group the child rows, so Selects may hold aggregates such as
	// json_agg to build a nested list. Include Table.Key.
	GroupBys []string
	// Objects build a nested json object per key from columns, the object
	// key is the column name (or its alias): {"attribute": {"a.id", "a.name"}}
	// becomes jsonb_build_object('id', a.id, 'name', a.name) AS attribute.
	Objects map[string][]string
	// Selects are the columns of the child item. Their names (or aliases)
	// must match the json tags of the item type.
	Selects []string
	// OrderBy is an optional sort expression of the child rows.
	OrderBy string
	// Wheres are optional extra conditions on the child rows.
	Wheres []squirrel.Sqlizer
}

type childRow struct {
	Key  string `db:"parent_key"`
	Data []byte `db:"items"`
}

func (c *Child) query(
	qb *squirrel.StatementBuilderType,
	keys []string,
) (string, []any, error) {
	inner := qb.
		Select(c.Table + "." + c.Key + "::text AS parent_key").
		Columns(c.Selects...).
		From(c.Table).
		Where(squirrel.Eq{c.Table + "." + c.Key: keys})
	for _, name := range sortedKeys(c.Objects) {
		inner = inner.Column(objectExpr(c.Objects[name]) + " AS " + name)
	}
	if c.OrderBy != "" {
		inner = inner.Column("(" + c.OrderBy + ") AS item_order")
	}
	for _, join := range c.Joins {
		inner = inner.Join(join)
	}
	for _, join := range c.LeftJoins {
		inner = inner.LeftJoin(join)
	}
	for _, join := range c.LeftJoinArgs {
		inner = inner.LeftJoin(join.Clause, join.Args...)
	}
	if len(c.GroupBys) > 0 {
		inner = inner.GroupBy(c.GroupBys...)
	}
	for _, where := range c.Wheres {
		inner = inner.Where(where)
	}
	innerSQL, args, err := inner.ToSql()
	if err != nil {
		return "", nil, err
	}

	items := "to_jsonb(t) - 'parent_key'"
	order := ""
	if c.OrderBy != "" {
		items = "to_jsonb(t) - 'parent_key' - 'item_order'"
		order = " ORDER BY t.item_order"
	}
	query := "SELECT t.parent_key, json_agg(" + items + order + ") AS items" +
		" FROM (" + innerSQL + ") t GROUP BY t.parent_key"
	return query, args, nil
}

func sortedKeys(objects map[string][]string) []string {
	names := make([]string, 0, len(objects))
	for name := range objects {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func objectExpr(columns []string) string {
	pairs := make([]string, len(columns))
	for i, column := range columns {
		key, expr := objectPair(column)
		pairs[i] = "'" + strings.ReplaceAll(key, "'", "''") + "', " + expr
	}
	return "jsonb_build_object(" + strings.Join(pairs, ", ") + ")"
}

func objectPair(column string) (key, expr string) {
	if i := strings.LastIndex(strings.ToLower(column), " as "); i >= 0 {
		return strings.TrimSpace(column[i+4:]), strings.TrimSpace(column[:i])
	}
	if i := strings.LastIndex(column, "."); i >= 0 {
		return column[i+1:], column
	}
	return column, column
}

// LoadChildren loads the Child list of every parent with one query and hands
// each parent its items through assign. Parents are matched by GetID(). A parent without rows gets an empty,
// non nil slice. Items are decoded from json, so the item type needs json
// tags matching the selected column names.
func LoadChildren[P interface{ GetID() string }, C any](
	ctx context.Context,
	db Connection,
	qb *squirrel.StatementBuilderType,
	parents []P,
	child Child,
	assign func(P, []C),
) error {
	if len(parents) == 0 {
		return nil
	}
	keys := make([]string, len(parents))
	for i, p := range parents {
		keys[i] = p.GetID()
	}

	query, args, err := child.query(qb, keys)
	if err != nil {
		return err
	}
	var rows []childRow
	if err := db.SelectContext(ctx, &rows, query, args...); err != nil {
		return err
	}

	byParent := make(map[string][]C, len(rows))
	for _, r := range rows {
		var items []C
		if err := json.Unmarshal(r.Data, &items); err != nil {
			return err
		}
		byParent[r.Key] = items
	}
	for i, p := range parents {
		items, found := byParent[keys[i]]
		if !found {
			items = []C{}
		}
		assign(p, items)
	}
	return nil
}
