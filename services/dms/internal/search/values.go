package search

import (
	"fmt"
	"math/big"
	"slices"
	"strconv"
	"uuid"

	"github.com/pradiptac/officeflow/services/dms/internal/templates"
)

// The values of fields are texts in one field of the index: template, key and value. A field
// in the index for each field of each template would be too many. The texts are in the same
// order as the values, so that the index can find everything between two of them.

func place(template uuid.UUID, key string) string { return template.String() + "." + key + "." }

// matchable tells whether the values of a field are there. Texts are found with words.
func matchable(f templates.Field) bool { return f.Type != "text" && f.Type != "textarea" }

// ordered tells whether something can be between two values.
func ordered(f templates.Field) bool {
	return slices.Contains([]string{"number", "decimal", "currency", "date", "datetime"}, f.Type)
}

// exact returns the values of a document for comparisons.
func exact(template uuid.UUID, fields []templates.Field, filled map[string]any) (out []string) {
	for _, f := range fields {
		if !matchable(f) {
			continue
		}
		for _, v := range stored(f, filled[f.Key]) {
			out = append(out, place(template, f.Key)+v)
		}
	}
	return out
}

// stored returns a value as a text, or several if it is a list.
func stored(f templates.Field, value any) []string {
	switch v := value.(type) {
	case bool:
		return []string{strconv.FormatBool(v)}
	case int64:
		return []string{number(new(big.Rat).SetInt64(v))}
	case float64: // from the database; whole numbers up to 2^53 are exact
		return []string{number(new(big.Rat).SetInt64(int64(v)))}
	case string:
		if f.Type == "decimal" || f.Type == "currency" {
			r, ok := new(big.Rat).SetString(v)
			if !ok {
				return nil
			}
			return []string{number(r)}
		}
		return []string{v} // dates and times in UTC are in order by themselves
	case []string:
		return v
	case []any:
		var out []string
		for _, option := range v {
			if s, ok := option.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

var (
	million = big.NewInt(1_000_000)
	middle  = new(big.Int).Exp(big.NewInt(10), big.NewInt(22), nil)
)

// number gives every number with up to 16 digits and 6 decimal places the same length.
// Zero is in the middle, so negative numbers are in order too.
func number(r *big.Rat) string {
	n := new(big.Int).Mul(r.Num(), million)
	n.Quo(n, r.Denom())
	return fmt.Sprintf("%023d", n.Add(n, middle))
}
