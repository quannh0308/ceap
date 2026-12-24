package writeup

import (
	"slices"
	"strings"
)

// uniqueShare is how close a key's distinct count must come to the row count: 44b profiles count distinct values
// with a sketch that is off by up to about 1%.
const uniqueShare = 0.98

// MainTable picks the table the brief counts first. Among the tables with a unique key, it takes the one whose key
// the other tables reference most; the key is the pk column when the table has one, else its entity key. With no such
// table, a table that holds more than half the family's rows leads; else the story's table, then the most rows.
func MainTable(tables []Table, storyTable string) Table {
	if len(tables) == 0 {
		return Table{}
	}
	best, bestRefs := -1, 0
	for i, t := range tables {
		if !uniqueKey(t) {
			continue
		}
		refs := references(t, tables)
		if refs > bestRefs || (refs == bestRefs && refs > 0 && before(t, tables[best], storyTable)) {
			best, bestRefs = i, refs
		}
	}
	if best >= 0 {
		return tables[best]
	}
	if most := slices.MaxFunc(tables, compareRows); 2*most.Rows > totalRows(tables) {
		return most
	}
	if i := slices.IndexFunc(tables, func(t Table) bool { return t.Name == storyTable }); i >= 0 {
		return tables[i]
	}
	return slices.MaxFunc(tables, compareRows)
}

func before(a, b Table, storyTable string) bool {
	if (a.Name == storyTable) != (b.Name == storyTable) {
		return a.Name == storyTable
	}
	return a.Rows > b.Rows
}

func compareRows(a, b Table) int {
	switch {
	case a.Rows > b.Rows:
		return 1
	case a.Rows < b.Rows:
		return -1
	}
	return 0
}

func keyOf(t Table) (Column, bool) {
	for _, name := range []string{"pk", t.Key} {
		if i := slices.IndexFunc(t.Columns, func(c Column) bool { return c.Name == name }); name != "" && i >= 0 {
			return t.Columns[i], true
		}
	}
	return Column{}, false
}

func uniqueKey(t Table) bool {
	k, ok := keyOf(t)
	return ok && t.Rows > 0 && float64(k.Distinct) >= uniqueShare*float64(t.Rows)
}

// references counts the other tables with a column that names this table's key: the key itself, or for a pk column
// <entity>_id and fk_<entity>_<entity>_id, where the entity is the table name after its first part.
func references(t Table, tables []Table) int {
	names := refNames(t)
	n := 0
	for _, o := range tables {
		if o.Name != t.Name && slices.ContainsFunc(o.Columns, func(c Column) bool { return slices.Contains(names, c.Name) }) {
			n++
		}
	}
	return n
}

func refNames(t Table) []string {
	k, _ := keyOf(t)
	if k.Name != "pk" {
		return []string{k.Name}
	}
	_, entity, ok := strings.Cut(t.Name, "_")
	if !ok {
		entity = t.Name
	}
	id := entity + "_id"
	return []string{id, "fk_" + entity + "_" + id}
}

func totalRows(tables []Table) int64 {
	var n int64
	for _, t := range tables {
		n += t.Rows
	}
	return n
}
