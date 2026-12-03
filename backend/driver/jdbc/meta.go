package jdbc

import (
	"context"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

// meta reads structure through the JDBC driver's DatabaseMetaData.
type meta struct{ s *session }

// table is a metadata result: column names and rows of text (nil for NULL).
type table struct {
	Columns []string    `json:"columns"`
	Rows    [][]*string `json:"rows"`
}

// col finds a column by name; drivers differ in the case of the labels they return.
func (t table) col(name string) int {
	for i, c := range t.Columns {
		if strings.EqualFold(c, name) {
			return i
		}
	}
	return -1
}

func (t table) get(row []*string, name string) string {
	if i := t.col(name); i >= 0 && i < len(row) && row[i] != nil {
		return *row[i]
	}
	return ""
}

func (m meta) call(ctx context.Context, what string, params map[string]any) (table, error) {
	var t table
	if m.s.catalog != "" {
		params["catalog"] = m.s.catalog
	}
	err := m.s.idle(ctx, "meta."+what, params, &t)
	return t, err
}

// Catalogs lists the databases on the server. Drivers that report none list the session's own.
func (m meta) Catalogs(ctx context.Context) ([]domain.Catalog, error) {
	var t table
	if err := m.s.idle(ctx, "meta.catalogs", map[string]any{}, &t); err != nil {
		return nil, err
	}
	var out []domain.Catalog
	for _, r := range t.Rows {
		if n := t.get(r, "TABLE_CAT"); n != "" {
			out = append(out, domain.Catalog{Name: n})
		}
	}
	if len(out) == 0 && m.s.catalog != "" {
		out = append(out, domain.Catalog{Name: m.s.catalog})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

var commonSystemSchemas = map[string]bool{
	"information_schema": true, "sys": true, "system": true, "sysibm": true, "sysproc": true, "sysfun": true,
	"syscat": true, "sysstat": true, "pg_catalog": true, "definition_schema": true,
}

func (s *session) isSystemSchema(name string) bool {
	n := strings.ToLower(name)
	if commonSystemSchemas[n] {
		return true
	}
	for _, x := range s.spec.SystemSchemas {
		if strings.EqualFold(x, name) {
			return true
		}
	}
	return false
}

// Schemas lists the schemas of the session's database.
func (m meta) Schemas(ctx context.Context) ([]domain.Schema, error) {
	t, err := m.call(ctx, "schemas", map[string]any{})
	if err != nil {
		return nil, err
	}
	var out []domain.Schema
	for _, r := range t.Rows {
		if n := t.get(r, "TABLE_SCHEM"); n != "" {
			out = append(out, domain.Schema{Name: n, System: m.s.isSystemSchema(n)})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// Objects lists tables, views, functions or procedures. The other kinds have no JDBC metadata call.
func (m meta) Objects(ctx context.Context, schema string, kind domain.ObjectKind) ([]domain.ObjectRef, error) {
	if schema == "" {
		schema = m.s.schema
	}
	params := map[string]any{}
	if schema != "" {
		params["schema"] = schema
	}
	var call, nameCol string
	switch kind {
	case domain.KindTable:
		call, nameCol, params["types"] = "tables", "TABLE_NAME", []string{"TABLE", "BASE TABLE"}
	case domain.KindView:
		call, nameCol, params["types"] = "tables", "TABLE_NAME", []string{"VIEW"}
	case domain.KindFunction:
		call, nameCol = "functions", "FUNCTION_NAME"
	case domain.KindProcedure:
		call, nameCol = "procedures", "PROCEDURE_NAME"
	case domain.KindMaterializedView, domain.KindSequence, domain.KindTrigger, domain.KindIndex, domain.KindType:
		return nil, errs.Newf(errs.NotSupported, "Listing %ss is not available through JDBC.", strings.ReplaceAll(string(kind), "_", " ")).
			WithHint("JDBC metadata has no call for it; run a query against the system catalog instead.")
	default:
		return nil, errs.Newf(errs.NotSupported, "Unknown object kind %q.", kind)
	}
	t, err := m.call(ctx, call, params)
	if err != nil {
		return nil, err
	}
	out := make([]domain.ObjectRef, 0, len(t.Rows))
	for _, r := range t.Rows {
		name := t.get(r, nameCol)
		if kind == domain.KindFunction || kind == domain.KindProcedure {
			// Some drivers report a overload as NAME;1 and a package member as PACKAGE.NAME; the plain name is what DDL asks for.
			name, _, _ = strings.Cut(name, ";")
		}
		sc := t.get(r, "TABLE_SCHEM")
		if sc == "" {
			sc = t.get(r, map[bool]string{true: "FUNCTION_SCHEM", false: "PROCEDURE_SCHEM"}[kind == domain.KindFunction])
		}
		out = append(out, domain.ObjectRef{Catalog: m.s.catalog, Schema: sc, Name: name, Kind: kind})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// Table describes one table or view from the JDBC metadata calls: columns, primary key, indexes and foreign keys.
func (m meta) Table(ctx context.Context, ref domain.ObjectRef) (domain.TableDetail, error) {
	schema := ref.Schema
	if schema == "" {
		schema = m.s.schema
	}
	params := func() map[string]any {
		p := map[string]any{"table": ref.Name}
		if schema != "" {
			p["schema"] = schema
		}
		return p
	}
	cols, err := m.call(ctx, "columns", params())
	if err != nil {
		return domain.TableDetail{}, err
	}
	if len(cols.Rows) == 0 {
		return domain.TableDetail{}, errs.Newf(errs.NotFound, "The table or view %q does not exist.", ref.Name)
	}
	keys, err := m.call(ctx, "keys", params())
	if err != nil {
		return domain.TableDetail{}, err
	}
	d := domain.TableDetail{Ref: ref, PrimaryKey: []string{}}
	d.Ref.Schema = schema
	d.Ref.Kind = domain.KindTable
	for _, r := range cols.Rows {
		pos, _ := strconv.Atoi(cols.get(r, "ORDINAL_POSITION"))
		size, _ := strconv.Atoi(cols.get(r, "COLUMN_SIZE"))
		digits, _ := strconv.Atoi(cols.get(r, "DECIMAL_DIGITS"))
		dataType, _ := strconv.Atoi(cols.get(r, "DATA_TYPE"))
		c := domain.ColumnInfo{
			Position:      pos,
			Name:          cols.get(r, "COLUMN_NAME"),
			TypeName:      typeName(cols.get(r, "TYPE_NAME"), dataType, size, digits),
			Nullable:      cols.get(r, "NULLABLE") != "0",
			Default:       cols.get(r, "COLUMN_DEF"),
			Comment:       cols.get(r, "REMARKS"),
			AutoIncrement: cols.get(r, "IS_AUTOINCREMENT") == "YES",
		}
		if cols.get(r, "IS_GENERATEDCOLUMN") == "YES" {
			// JDBC says a column is generated but not by which expression; the expression stays empty.
			c.Generated = &domain.Generated{}
		}
		d.Columns = append(d.Columns, c)
	}
	sort.SliceStable(d.Columns, func(i, j int) bool { return d.Columns[i].Position < d.Columns[j].Position })
	type kc struct {
		seq  int
		name string
	}
	var ks []kc
	pkName := ""
	for _, r := range keys.Rows {
		seq, _ := strconv.Atoi(keys.get(r, "KEY_SEQ"))
		ks = append(ks, kc{seq, keys.get(r, "COLUMN_NAME")})
		pkName = keys.get(r, "PK_NAME")
	}
	sort.Slice(ks, func(i, j int) bool { return ks[i].seq < ks[j].seq })
	for _, k := range ks {
		d.PrimaryKey = append(d.PrimaryKey, k.name)
	}

	// The table comment is the REMARKS of the one row getTables returns for this name; a view has the type VIEW.
	tp := params()
	tp["types"] = []string{"TABLE", "BASE TABLE", "VIEW", "SYSTEM TABLE"}
	if tbl, err := m.call(ctx, "tables", tp); err == nil {
		for _, r := range tbl.Rows {
			if strings.EqualFold(tbl.get(r, "TABLE_NAME"), ref.Name) {
				d.Comment = tbl.get(r, "REMARKS")
				if strings.EqualFold(tbl.get(r, "TABLE_TYPE"), "VIEW") {
					d.Ref.Kind = domain.KindView
				}
				break
			}
		}
	} else {
		return domain.TableDetail{}, err
	}

	idx, err := m.call(ctx, "indexes", params())
	if err != nil {
		return domain.TableDetail{}, err
	}
	type part struct {
		pos  int
		name string
	}
	byName := map[string]*domain.IndexInfo{}
	order := []string{}
	parts := map[string][]part{}
	for _, r := range idx.Rows {
		name := idx.get(r, "INDEX_NAME")
		if name == "" { // the row of table statistics
			continue
		}
		if _, ok := byName[name]; !ok {
			ix := &domain.IndexInfo{Name: name, Unique: idx.get(r, "NON_UNIQUE") == "0" || strings.EqualFold(idx.get(r, "NON_UNIQUE"), "false"),
				Primary: pkName != "" && name == pkName, Where: idx.get(r, "FILTER_CONDITION")}
			switch idx.get(r, "TYPE") {
			case "1":
				ix.Method = "clustered"
			case "2":
				ix.Method = "hashed"
			}
			byName[name] = ix
			order = append(order, name)
		}
		pos, _ := strconv.Atoi(idx.get(r, "ORDINAL_POSITION"))
		parts[name] = append(parts[name], part{pos, idx.get(r, "COLUMN_NAME")})
	}
	for _, name := range order {
		ps := parts[name]
		sort.SliceStable(ps, func(i, j int) bool { return ps[i].pos < ps[j].pos })
		for _, p := range ps {
			byName[name].Columns = append(byName[name].Columns, p.name)
		}
		d.Indexes = append(d.Indexes, *byName[name])
	}
	if len(d.PrimaryKey) > 0 && !slices.ContainsFunc(d.Indexes, func(ix domain.IndexInfo) bool { return ix.Primary }) {
		// Some drivers name the key's constraint differently from its index; the unique index on exactly the key columns is it.
		for i, ix := range d.Indexes {
			if ix.Unique && slices.Equal(ix.Columns, d.PrimaryKey) {
				d.Indexes[i].Primary = true
				break
			}
		}
	}
	sort.SliceStable(d.Indexes, func(i, j int) bool { return d.Indexes[i].Primary && !d.Indexes[j].Primary })

	fk, err := m.call(ctx, "fkeys", params())
	if err != nil {
		return domain.TableDetail{}, err
	}
	var fks []*domain.ForeignKey
	var cur *domain.ForeignKey
	rows := slices.Clone(fk.Rows)
	// getImportedKeys is ordered by the referenced table, then KEY_SEQ; group by constraint name, and by KEY_SEQ restarting when a driver gives no name.
	sort.SliceStable(rows, func(i, j int) bool {
		return fk.get(rows[i], "FK_NAME")+fk.get(rows[i], "PKTABLE_NAME") < fk.get(rows[j], "FK_NAME")+fk.get(rows[j], "PKTABLE_NAME")
	})
	for _, r := range rows {
		seq, _ := strconv.Atoi(fk.get(r, "KEY_SEQ"))
		if cur == nil || seq <= 1 && len(cur.Columns) > 0 || fk.get(r, "FK_NAME") != cur.Name {
			upd, del := jdbcRule(fk.get(r, "UPDATE_RULE")), jdbcRule(fk.get(r, "DELETE_RULE"))
			def, _ := strconv.Atoi(fk.get(r, "DEFERRABILITY"))
			cur = &domain.ForeignKey{Name: fk.get(r, "FK_NAME"), RefSchema: fk.get(r, "PKTABLE_SCHEM"), RefTable: fk.get(r, "PKTABLE_NAME"),
				OnUpdate: upd, OnDelete: del, Deferrable: def == 5 || def == 6, InitiallyDeferred: def == 5}
			fks = append(fks, cur)
		}
		cur.Columns = append(cur.Columns, fk.get(r, "FKCOLUMN_NAME"))
		cur.RefColumns = append(cur.RefColumns, fk.get(r, "PKCOLUMN_NAME"))
	}
	for _, f := range fks {
		d.ForeignKeys = append(d.ForeignKeys, *f)
	}
	d.Normalize()
	return d, nil
}

// jdbcRule maps the DatabaseMetaData importedKey* constants. A driver that sends no value (Oracle has no ON UPDATE) gives "".
func jdbcRule(v string) string {
	n, err := strconv.Atoi(v)
	if err != nil {
		return ""
	}
	switch n {
	case 0:
		return "CASCADE"
	case 1:
		return "RESTRICT"
	case 2:
		return "SET NULL"
	case 4:
		return "SET DEFAULT"
	}
	return "NO ACTION"
}

// SearchColumns finds columns by name through getColumns.
func (m meta) SearchColumns(ctx context.Context, schema, text string, limit int) ([]domain.ColumnMatch, error) {
	params := map[string]any{}
	if schema == "" {
		schema = m.s.schema
	}
	if schema != "" {
		params["schema"] = schema
	}
	t, err := m.call(ctx, "columns", params)
	if err != nil {
		return nil, err
	}
	needle := strings.ToLower(text)
	out := []domain.ColumnMatch{}
	for _, r := range t.Rows {
		col := t.get(r, "COLUMN_NAME")
		if !strings.Contains(strings.ToLower(col), needle) {
			continue
		}
		if len(out) == limit {
			break
		}
		out = append(out, domain.ColumnMatch{
			Object: domain.ObjectRef{Catalog: m.s.catalog, Schema: t.get(r, "TABLE_SCHEM"), Name: t.get(r, "TABLE_NAME"), Kind: domain.KindTable}, Column: col})
	}
	return out, nil
}

// typeName adds the length or precision to a column type: VARCHAR(100), DECIMAL(10,2).
func typeName(base string, dataType, size, digits int) string {
	if base == "" || strings.Contains(base, "(") || size <= 0 {
		return base
	}
	switch dataType {
	case 1, 12, -15, -9, -2, -3: // CHAR, VARCHAR, NCHAR, NVARCHAR, BINARY, VARBINARY
		if size < 1<<20 {
			return base + "(" + strconv.Itoa(size) + ")"
		}
	case 2, 3: // NUMERIC, DECIMAL
		if size < 1000 && digits >= 0 {
			return base + "(" + strconv.Itoa(size) + "," + strconv.Itoa(digits) + ")"
		}
	}
	return base
}
