package finder

import (
	"testing"

	"github.com/Masterminds/squirrel"
)

func TestChildQuery(t *testing.T) {
	qb := squirrel.StatementBuilder.PlaceholderFormat(squirrel.Dollar)
	child := Child{
		Table:   "loyalty_post_branches",
		Key:     "post_id",
		Joins:   []string{"branches b ON b.id = loyalty_post_branches.branch_id"},
		Selects: []string{"b.id", "b.code", "b.name"},
		OrderBy: "b.name->>'ar'",
	}

	query, args, err := child.query(&qb, []string{"p1", "p2"})
	if err != nil {
		t.Fatal(err)
	}

	want := "SELECT t.parent_key, json_agg(to_jsonb(t) - 'parent_key' - 'item_order' ORDER BY t.item_order) AS items" +
		" FROM (SELECT loyalty_post_branches.post_id::text AS parent_key, b.id, b.code, b.name, (b.name->>'ar') AS item_order" +
		" FROM loyalty_post_branches JOIN branches b ON b.id = loyalty_post_branches.branch_id" +
		" WHERE loyalty_post_branches.post_id IN ($1,$2)) t GROUP BY t.parent_key"
	if query != want {
		t.Fatalf("query:\n%s\nwant:\n%s", query, want)
	}
	if len(args) != 2 {
		t.Fatalf("args = %v, want 2", args)
	}
}

func TestChildQueryWithoutOrder(t *testing.T) {
	qb := squirrel.StatementBuilder.PlaceholderFormat(squirrel.Dollar)
	child := Child{Table: "tags", Key: "item_id", Selects: []string{"tags.id"}}

	query, _, err := child.query(&qb, []string{"i1"})
	if err != nil {
		t.Fatal(err)
	}

	want := "SELECT t.parent_key, json_agg(to_jsonb(t) - 'parent_key') AS items" +
		" FROM (SELECT tags.item_id::text AS parent_key, tags.id FROM tags WHERE tags.item_id IN ($1)) t GROUP BY t.parent_key"
	if query != want {
		t.Fatalf("query:\n%s\nwant:\n%s", query, want)
	}
}

func TestChildQueryLeftJoins(t *testing.T) {
	qb := squirrel.StatementBuilder.PlaceholderFormat(squirrel.Dollar)
	child := Child{
		Table:     "meal_recipes",
		Key:       "meal_id",
		Joins:     []string{"recipes r ON r.id = meal_recipes.recipe_id"},
		LeftJoins: []string{"categories c ON c.id = r.category_id"},
		Selects:   []string{"r.id", "c.name AS category_name"},
	}

	query, _, err := child.query(&qb, []string{"m1"})
	if err != nil {
		t.Fatal(err)
	}

	want := "SELECT t.parent_key, json_agg(to_jsonb(t) - 'parent_key') AS items" +
		" FROM (SELECT meal_recipes.meal_id::text AS parent_key, r.id, c.name AS category_name" +
		" FROM meal_recipes JOIN recipes r ON r.id = meal_recipes.recipe_id" +
		" LEFT JOIN categories c ON c.id = r.category_id" +
		" WHERE meal_recipes.meal_id IN ($1)) t GROUP BY t.parent_key"
	if query != want {
		t.Fatalf("query: %s, want: %s", query, want)
	}
}

func TestChildQueryJoinArgsAndGroupBys(t *testing.T) {
	qb := squirrel.StatementBuilder.PlaceholderFormat(squirrel.Dollar)
	child := Child{
		Table:        "product_addon_options",
		Key:          "product_id",
		Joins:        []string{"addons a ON a.id = product_addon_options.addon_id"},
		LeftJoinArgs: []ChildJoin{{Clause: "pricelist_product_addon_options ppao ON ppao.product_id = product_addon_options.product_id AND ppao.pricelist_id = ?", Args: []any{"pl1"}}},
		Selects:      []string{"a.id", "json_agg(ppao.price) AS options"},
		GroupBys:     []string{"product_addon_options.product_id", "a.id"},
	}

	query, args, err := child.query(&qb, []string{"p1"})
	if err != nil {
		t.Fatal(err)
	}

	want := "SELECT t.parent_key, json_agg(to_jsonb(t) - 'parent_key') AS items" +
		" FROM (SELECT product_addon_options.product_id::text AS parent_key, a.id, json_agg(ppao.price) AS options" +
		" FROM product_addon_options JOIN addons a ON a.id = product_addon_options.addon_id" +
		" LEFT JOIN pricelist_product_addon_options ppao ON ppao.product_id = product_addon_options.product_id AND ppao.pricelist_id = $1" +
		" WHERE product_addon_options.product_id IN ($2)" +
		" GROUP BY product_addon_options.product_id, a.id) t GROUP BY t.parent_key"
	if query != want {
		t.Fatalf("query: %s, want: %s", query, want)
	}
	if len(args) != 2 || args[0] != "pl1" {
		t.Fatalf("args = %v, want the join argument first", args)
	}
}

func TestChildQueryObjects(t *testing.T) {
	qb := squirrel.StatementBuilder.PlaceholderFormat(squirrel.Dollar)
	child := Child{
		Table:   "product_attribute_options",
		Key:     "product_id",
		Selects: []string{"ao.id"},
		Objects: map[string][]string{
			"uom":       {"uoms.id", "uoms.name AS label"},
			"attribute": {"a.id", "a.name"},
		},
	}

	query, _, err := child.query(&qb, []string{"p1"})
	if err != nil {
		t.Fatal(err)
	}

	want := "SELECT t.parent_key, json_agg(to_jsonb(t) - 'parent_key') AS items" +
		" FROM (SELECT product_attribute_options.product_id::text AS parent_key, ao.id," +
		" jsonb_build_object('id', a.id, 'name', a.name) AS attribute," +
		" jsonb_build_object('id', uoms.id, 'label', uoms.name) AS uom" +
		" FROM product_attribute_options WHERE product_attribute_options.product_id IN ($1)) t GROUP BY t.parent_key"
	if query != want {
		t.Fatalf("query: %s, want: %s", query, want)
	}
}
