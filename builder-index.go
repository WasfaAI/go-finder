package finder

import (
	"context"
	"errors"
	"net/url"
	"strings"

	"github.com/Masterminds/squirrel"
)

var ErrNoSelectsSlice = errors.New("selects must be a pointer to a []string")

func resolveIndexGroupBys(
	tableName string,
	groupBys *[]string,
	disableDefault bool,
) *[]string {
	if groupBys != nil {
		return groupBys
	}
	if disableDefault {
		return &[]string{}
	}

	return &[]string{tableName + ".id"}
}

type ConfigIndex struct {
	// Timezone modifies the timezone of filters on the FromToCol timestamp
	// column values, the name is taken to be a location name corresponding to a
	// file in the IANA Time Zone database, such as "Africa/Tripoli".
	// defaults to 'UTC' when nil
	//
	// WHERE
	//     (table.created_at, table.created_at)
	// OVERLAPS (
	//  '2024-01-16T00:00:00Z'::TIMESTAMP AT TIME ZONE 'UTC',
	//  '2024-01-19T23:59:59Z'::TIMESTAMP AT TIME ZONE 'UTC'
	// )
	IDColumn  *string
	Timezone  *string
	FromToCol *string
	DB        Connection
	QB        *squirrel.StatementBuilderType
	// IsPublic is special where clause for "table.is_disabled" column
	// it can be used directly or add that to the wheres slice if the column
	// has another name for an active state
	IsPublic bool
	Joins    *[]string
	// JoinExprs are LEFT JOINs applied after Joins whose SQL carries "?"
	// placeholders bound to Args, so a join can filter on a caller value
	// without writing it into the SQL string.
	JoinExprs *[]JoinExpr
	Selects   *[]string
	GroupBys  *[]string
	// DisableDefaultGroupBy prevents IndexBuilder from implicitly grouping by
	// the model's id when GroupBys is nil. The default remains false for
	// backwards compatibility. An explicitly supplied GroupBys still wins.
	DisableDefaultGroupBy bool
	CTEs                  *[]string
	Wheres                *[]squirrel.Sqlizer
	// FilterWheres applies caller-built filters after RawTotal is calculated.
	// The filtered total and returned rows include these conditions, while the
	// raw total continues to describe the base data set defined by Wheres.
	FilterWheres *[]squirrel.Sqlizer
	// RawTotal supplies a caller-computed unfiltered total and skips finder's
	// raw-total query. Nil preserves the existing behavior.
	RawTotal *uint64

	// PGInfo contains a map of table names
	// each key will have string slice containing sorted columns
	PGInfo map[string][]string

	// OverrideSort used to write the OrderBy string directly
	OverrideSort string

	FilterExprs map[string]string
}

type configFinder struct {
	DB           Connection
	QB           *squirrel.StatementBuilderType
	FromToCol    *string
	GroupBys     *[]string
	IsPublic     bool
	Meta         *Meta
	Model        Model
	Results      *squirrel.SelectBuilder
	IDColumn     *string
	Timezone     *string
	UrlQuery     *URLQuery
	UrlValues    *url.Values
	OverrideSort string
	FilterExprs  map[string]string
}

func hasIndexFilters(urlValues url.Values, c *ConfigIndex) bool {
	if c.FilterWheres != nil && len(*c.FilterWheres) > 0 {
		return true
	}
	if c.IsPublic || urlValues.Has("from") {
		return true
	}
	return strings.TrimSpace(urlValues.Get("filters")) != "" ||
		strings.TrimSpace(urlValues.Get("q")) != ""
}

func IndexBuilder[T Model](
	urlValues url.Values,
	c *ConfigIndex,
) (*IndexResponse[T], error) {
	var model T
	modelList := []T{}
	var indexResponse IndexResponse[T]

	tableName := model.TableName()
	c.GroupBys = resolveIndexGroupBys(
		tableName,
		c.GroupBys,
		c.DisableDefaultGroupBy,
	)
	if c.Selects == nil {
		return nil, ErrNoSelectsSlice
	}
	results := c.QB.
		Select(*c.Selects...).
		From(tableName)
	if c.Joins != nil {
		for _, join := range *c.Joins {
			results = results.LeftJoin(join)
		}
	}
	if c.JoinExprs != nil {
		for _, join := range *c.JoinExprs {
			results = results.LeftJoin(join.SQL, join.Args...)
		}
	}
	if c.Wheres != nil {
		if len(*c.Wheres) != 0 {
			for _, where := range *c.Wheres {
				results = results.Where(where)
			}
		}
	}

	if c.CTEs != nil {
		for _, cte := range *c.CTEs {
			results = results.Prefix(cte)
		}
	}

	// parse filter, sort and q params ------ ---------------------------------
	var meta Meta
	meta.SearchColumns = model.SearchFields()
	meta.Columns = model.Columns(c.PGInfo)

	cf := &configFinder{
		DB:           c.DB,
		QB:           c.QB,
		GroupBys:     c.GroupBys,
		IsPublic:     c.IsPublic,
		Meta:         &meta,
		Model:        model,
		Results:      &results,
		IDColumn:     c.IDColumn,
		Timezone:     c.Timezone,
		UrlQuery:     &URLQuery{},
		UrlValues:    &urlValues,
		FromToCol:    c.FromToCol,
		OverrideSort: c.OverrideSort,
		FilterExprs:  c.FilterExprs,
	}
	if c.RawTotal == nil {
		if err := rawTotal(cf); err != nil {
			return nil, err
		}
	} else {
		meta.RawTotal = *c.RawTotal
	}
	if c.FilterWheres != nil {
		for _, where := range *c.FilterWheres {
			results = results.Where(where)
		}
	}
	if err := find(cf); err != nil {
		return nil, err
	}

	// getting total count of filtered result ---------------------------------
	meta.Total = meta.RawTotal
	if hasIndexFilters(urlValues, c) {
		var total uint64
		totalQuery, args, err := c.QB.
			Select(`COUNT(*)`).
			FromSelect(results, "results").
			ToSql()
		if err != nil {
			return nil, err
		}
		row := c.DB.QueryRowContext(context.Background(), totalQuery, args...)
		if err := row.Scan(&total); err != nil {
			total = 0
		}
		meta.Total = total
	}

	// choose to not paginate results -----------------------------------------
	showAllResults := urlValues.Has("all")
	if showAllResults {
		cf.UrlQuery.Page = 1
		cf.UrlQuery.Paginate = meta.Total
	}

	// build meta and query the results ---------------------------------------
	metaBuilder(&meta, cf.UrlQuery)

	query, args, err := results.
		Limit(meta.Paginate).
		Offset(meta.From - 1).
		ToSql()
	if err != nil {
		return nil, err
	}
	indexResponse.Query = &query
	indexResponse.Args = &args
	if err := c.DB.
		SelectContext(
			context.Background(),
			&modelList,
			query,
			args...,
		); err != nil {
		return &indexResponse, err
	}

	indexResponse.Meta = &meta
	indexResponse.Data = &modelList

	return &indexResponse, nil
}

// JoinExpr is a join clause with bound arguments, see ConfigIndex.JoinExprs.
type JoinExpr struct {
	SQL  string
	Args []any
}
