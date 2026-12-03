// Package dashboard keeps charts (a saved SELECT bound to a connection, with a chart type and a column mapping) and
// dashboards (a grid of chart and text tiles), and runs charts. Every run goes through the Guard as a read, on a
// read-only session, with a row cap, a time cap and cancel. The UI draws; this package only returns rows.
package dashboard

import (
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

// ChartType is how a result is drawn.
type ChartType string

// The chart types. Donut is a pie with a hole; heatmap needs two category columns and a value.
const (
	Bar     ChartType = "bar"
	Line    ChartType = "line"
	Area    ChartType = "area"
	Pie     ChartType = "pie"
	Donut   ChartType = "donut"
	Scatter ChartType = "scatter"
	Table   ChartType = "table"
	Number  ChartType = "number"
	Heatmap ChartType = "heatmap"
)

// ChartTypes lists every type, in the order the builder offers them.
var ChartTypes = []ChartType{Bar, Line, Area, Pie, Donut, Scatter, Heatmap, Number, Table}

// Valid reports whether t is a known type.
func (t ChartType) Valid() bool {
	for _, k := range ChartTypes {
		if k == t {
			return true
		}
	}
	return false
}

// Mapping says which result columns feed which part of the chart.
//
//	bar, line, area: X is the category or time column, Y the value columns. Series splits one Y column into one line
//	                 per distinct value (long format). Y2 lists the Y columns drawn on a second (right) axis.
//	pie, donut:      X is the label, Y has exactly one value column.
//	scatter:         X and Y[0] are numbers; Series colours the points.
//	heatmap:         X and Series are the two category axes, Y[0] is the cell value.
//	number:          Y[0] is the value (see Options.Aggregate).
//	table:           Y optionally lists the columns to show (empty means all).
type Mapping struct {
	X      string   `json:"x,omitempty"`
	Y      []string `json:"y,omitempty"`
	Y2     []string `json:"y2,omitempty"`
	Series string   `json:"series,omitempty"`
}

// Option values.
const (
	LegendBottom = "bottom"
	LegendRight  = "right"
	LegendTop    = "top"
	LegendNone   = "none"
)

// Options are the look of a chart. The zero value is a sensible chart.
type Options struct {
	Stacked bool `json:"stacked,omitempty"`
	// Legend is bottom (the default when empty), right, top or none.
	Legend string `json:"legend,omitempty"`
	Labels bool   `json:"labels,omitempty"` // value labels on the marks
	Smooth bool   `json:"smooth,omitempty"` // curved lines
	// Palette names a colour set of the UI; it is validated against PaletteNames.
	Palette string `json:"palette,omitempty"`
	// Aggregate reduces a column to one value for the number chart: first (default), last, sum, avg, min, max, count.
	Aggregate string `json:"aggregate,omitempty"`
	Prefix    string `json:"prefix,omitempty"`
	Suffix    string `json:"suffix,omitempty"`
	Decimals  *int   `json:"decimals,omitempty"` // digits after the point for numbers, 0 to 8
	XTitle    string `json:"xTitle,omitempty"`
	YTitle    string `json:"yTitle,omitempty"`
}

// PaletteNames are the colour sets the UI offers. The UI owns the colours; the core keeps the name.
var PaletteNames = []string{"default", "warm"}

// ParamType is the type of a chart or dashboard variable.
type ParamType string

// The variable types. A daterange is two values, used as {{name.from}} and {{name.to}}.
const (
	ParamText      ParamType = "text"
	ParamNumber    ParamType = "number"
	ParamDate      ParamType = "date"
	ParamBool      ParamType = "bool"
	ParamDateRange ParamType = "daterange"
)

// ParamDef declares one variable used in the SQL as {{name}}. Values are bound, never pasted into the text.
type ParamDef struct {
	Name  string    `json:"name"`
	Label string    `json:"label,omitempty"`
	Type  ParamType `json:"type"`
	// Default is used when a run gives no value: a string, a number, a bool, or {"from","to"} for a daterange.
	Default any `json:"default,omitempty"`
}

// Chart is a saved SELECT with its drawing instructions.
type Chart struct {
	ID             string              `json:"id"`
	Name           string              `json:"name"`
	ConnectionID   domain.ConnectionID `json:"connectionId"`
	ConnectionName string              `json:"connectionName,omitempty"` // filled on reads; not stored
	Database       string              `json:"database,omitempty"`
	Schema         string              `json:"schema,omitempty"`
	SQL            string              `json:"sql"`
	Type           ChartType           `json:"type"`
	Mapping        Mapping             `json:"mapping"`
	Options        Options             `json:"options"`
	Params         []ParamDef          `json:"params"`
	// RowLimit and TimeoutSec cap one run; 0 means the default (DefaultRowLimit, DefaultTimeoutSec).
	RowLimit   int       `json:"rowLimit,omitempty"`
	TimeoutSec int       `json:"timeoutSec,omitempty"`
	CreatedAt  time.Time `json:"createdAt"`
	UpdatedAt  time.Time `json:"updatedAt"`
}

// Limits of one run.
const (
	DefaultRowLimit   = 5_000
	MaxRowLimit       = 50_000
	DefaultTimeoutSec = 30
	MaxTimeoutSec     = 300
	MaxSQLBytes       = 64 << 10
	maxNameRunes      = 120
	maxTextBytes      = 8 << 10
)

// TileKind says what a dashboard tile holds.
type TileKind string

// The tile kinds.
const (
	TileChart TileKind = "chart"
	TileText  TileKind = "text"
)

// Grid is the layout grid: GridCols columns of any number of rows.
const (
	GridCols  = 12
	MaxTiles  = 60
	MaxTileH  = 40
	maxGridY  = 1000
	MinEveryS = 10
	MaxEveryS = 86_400
)

// Tile is one cell of the dashboard grid: a chart (ChartID set) or a note (Text set).
type Tile struct {
	ID      string   `json:"id"`
	Kind    TileKind `json:"kind"`
	ChartID string   `json:"chartId,omitempty"`
	Text    string   `json:"text,omitempty"`
	X       int      `json:"x"`
	Y       int      `json:"y"`
	W       int      `json:"w"`
	H       int      `json:"h"`
}

// RefreshRule says when a dashboard reloads its charts while it is open.
type RefreshRule string

// The refresh rules. Manual loads the last result of each chart (running it once when there is none) and then waits
// for the user; on_open runs every chart each time the dashboard is opened; interval also runs them every EverySeconds.
const (
	RefreshManual   RefreshRule = "manual"
	RefreshOnOpen   RefreshRule = "on_open"
	RefreshInterval RefreshRule = "interval"
)

// Refresh is a dashboard's refresh rule.
type Refresh struct {
	Rule         RefreshRule `json:"rule"`
	EverySeconds int         `json:"everySeconds,omitempty"`
}

// Dashboard is a named grid of tiles.
type Dashboard struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	Tiles       []Tile    `json:"tiles"`
	Refresh     Refresh   `json:"refresh"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

var identRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)

func invalid(field, msg string) *errs.Error {
	return errs.New(errs.InvalidArgument, msg).WithDetail("field: " + field)
}

func checkName(field, s string) error {
	s = strings.TrimSpace(s)
	switch {
	case s == "":
		return invalid(field, "A name is required.")
	case utf8.RuneCountInString(s) > maxNameRunes:
		return invalid(field, fmt.Sprintf("The name is longer than %d characters.", maxNameRunes))
	case hasControl(s):
		return invalid(field, "The name has control characters.")
	}
	return nil
}

func hasControl(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

func checkColumn(field, name string) error {
	if name == "" || len(name) > 255 || hasControl(name) {
		return invalid(field, "A column name is empty, too long or has control characters.")
	}
	return nil
}

// Validate checks the structure of a chart: the type, the mapping for that type, the options, the variables and the
// limits. Column names cannot be checked against a result here; CheckColumns does that after a run.
func (c Chart) Validate() error {
	if err := checkName("name", c.Name); err != nil {
		return err
	}
	if strings.TrimSpace(c.SQL) == "" {
		return invalid("sql", "The chart has no SQL.")
	}
	if len(c.SQL) > MaxSQLBytes {
		return invalid("sql", fmt.Sprintf("The SQL is longer than %d KiB.", MaxSQLBytes>>10))
	}
	if !c.Type.Valid() {
		return invalid("type", fmt.Sprintf("Unknown chart type %q.", c.Type))
	}
	if c.RowLimit < 0 || c.RowLimit > MaxRowLimit {
		return invalid("rowLimit", fmt.Sprintf("The row limit must be between 1 and %d (0 for the default).", MaxRowLimit))
	}
	if c.TimeoutSec < 0 || c.TimeoutSec > MaxTimeoutSec {
		return invalid("timeoutSec", fmt.Sprintf("The time limit must be between 1 and %d seconds (0 for the default).", MaxTimeoutSec))
	}
	if err := c.Mapping.validate(c.Type, c.Options); err != nil {
		return err
	}
	if err := c.Options.validate(); err != nil {
		return err
	}
	return validateParams(c.SQL, c.Params)
}

func (m Mapping) validate(t ChartType, o Options) error {
	for _, y := range m.Y {
		if err := checkColumn("mapping.y", y); err != nil {
			return err
		}
	}
	for _, name := range []string{m.X, m.Series} {
		if name != "" {
			if err := checkColumn("mapping", name); err != nil {
				return err
			}
		}
	}
	need := func(ok bool, msg string) error {
		if ok {
			return nil
		}
		return invalid("mapping", msg)
	}
	switch t {
	case Bar, Line, Area:
		if err := need(m.X != "" && len(m.Y) > 0, "Pick the X column and at least one Y column."); err != nil {
			return err
		}
		if err := need(m.Series == "" || len(m.Y) == 1, "Split by series works with exactly one Y column."); err != nil {
			return err
		}
		for _, y2 := range m.Y2 {
			if !contains(m.Y, y2) {
				return invalid("mapping.y2", fmt.Sprintf("The right-axis column %q is not one of the Y columns.", y2))
			}
		}
		if len(m.Y2) > 0 {
			if err := need(m.Series == "" && !o.Stacked && len(m.Y2) < len(m.Y), "A second axis needs at least one column per axis, no series split and no stacking."); err != nil {
				return err
			}
		}
	case Pie, Donut:
		return need(m.X != "" && len(m.Y) == 1, "Pick the label column and one value column.")
	case Scatter:
		return need(m.X != "" && len(m.Y) == 1, "Pick the X column and one Y column.")
	case Heatmap:
		return need(m.X != "" && m.Series != "" && len(m.Y) == 1, "Pick the two category columns and one value column.")
	case Number:
		return need(len(m.Y) == 1, "Pick the value column.")
	case Table:
	}
	return nil
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func (o Options) validate() error {
	switch o.Legend {
	case "", LegendBottom, LegendRight, LegendTop, LegendNone:
	default:
		return invalid("options.legend", "The legend is bottom, right, top or none.")
	}
	if o.Palette != "" && !contains(PaletteNames, o.Palette) {
		return invalid("options.palette", "Unknown palette "+fmt.Sprintf("%q.", o.Palette))
	}
	switch o.Aggregate {
	case "", "first", "last", "sum", "avg", "min", "max", "count":
	default:
		return invalid("options.aggregate", "The aggregate is first, last, sum, avg, min, max or count.")
	}
	if o.Decimals != nil && (*o.Decimals < 0 || *o.Decimals > 8) {
		return invalid("options.decimals", "Decimals must be between 0 and 8.")
	}
	for _, s := range []string{o.Prefix, o.Suffix, o.XTitle, o.YTitle} {
		if utf8.RuneCountInString(s) > 60 || hasControl(s) {
			return invalid("options", "A prefix, suffix or axis title is too long or has control characters.")
		}
	}
	return nil
}

// Validate checks a dashboard: its name, refresh rule and tiles.
func (d Dashboard) Validate() error {
	if err := checkName("name", d.Name); err != nil {
		return err
	}
	if len(d.Description) > maxTextBytes {
		return invalid("description", "The description is too long.")
	}
	switch d.Refresh.Rule {
	case RefreshManual, RefreshOnOpen:
		if d.Refresh.EverySeconds != 0 {
			return invalid("refresh.everySeconds", "Only the interval rule has a period.")
		}
	case RefreshInterval:
		if d.Refresh.EverySeconds < MinEveryS || d.Refresh.EverySeconds > MaxEveryS {
			return invalid("refresh.everySeconds", fmt.Sprintf("The refresh period must be between %d and %d seconds.", MinEveryS, MaxEveryS))
		}
	default:
		return invalid("refresh.rule", "The refresh rule is manual, on_open or interval.")
	}
	if len(d.Tiles) > MaxTiles {
		return invalid("tiles", fmt.Sprintf("A dashboard holds at most %d tiles.", MaxTiles))
	}
	seen := map[string]bool{}
	for i, t := range d.Tiles {
		if t.ID == "" || seen[t.ID] {
			return invalid(fmt.Sprintf("tiles[%d].id", i), "Every tile needs its own id.")
		}
		seen[t.ID] = true
		switch t.Kind {
		case TileChart:
			if t.ChartID == "" || t.Text != "" {
				return invalid(fmt.Sprintf("tiles[%d]", i), "A chart tile names a chart and has no text.")
			}
		case TileText:
			if t.ChartID != "" || len(t.Text) > maxTextBytes {
				return invalid(fmt.Sprintf("tiles[%d]", i), "A text tile has text (up to 8 KiB) and no chart.")
			}
		default:
			return invalid(fmt.Sprintf("tiles[%d].kind", i), "A tile is a chart or a text.")
		}
		if t.W < 1 || t.X < 0 || t.X+t.W > GridCols || t.H < 1 || t.H > MaxTileH || t.Y < 0 || t.Y > maxGridY {
			return invalid(fmt.Sprintf("tiles[%d]", i), fmt.Sprintf("A tile sits inside a grid of %d columns (x, y from 0; w from 1; h from 1 to %d).", GridCols, MaxTileH))
		}
	}
	return nil
}
