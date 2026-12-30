package nutrition

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"unicode"
)

// USDA's whole foods, built in so that searching needs no key, no internet and
// tells nobody what is eaten. Made by cmd/fooddata.
//
//go:embed usda.json.gz
var usdaPack []byte

// Food is a food with its nutrients per 100 g.
type Food struct {
	ID       int       `json:"id"` // FoodData Central's
	Name     string    `json:"name"`
	Per100g  Facts     `json:"per_100g"`
	Portions []Portion `json:"portions"`

	words []string
}

// Portion is a household measure: "1 cup, chopped" is 91 g.
type Portion struct {
	Label string  `json:"label"`
	Grams float64 `json:"grams"`
}

// Pack is the file cmd/fooddata writes. Values are in the order of Keys, null
// where USDA has no figure.
type Pack struct {
	Source string     `json:"source"`
	Keys   []string   `json:"keys"`
	Foods  []PackFood `json:"foods"`
}

type PackFood struct {
	ID       int        `json:"i"`
	Name     string     `json:"n"`
	Values   []*float64 `json:"v"`
	Portions []Portion  `json:"p,omitempty"`
}

// USDA is the built-in foods, read on first use.
var USDA = sync.OnceValues(func() (*Foods, error) { return readPack(usdaPack) })

// Foods is a searchable set of foods.
type Foods struct {
	Source string
	list   []Food
	byID   map[int]int
}

func readPack(b []byte) (*Foods, error) {
	z, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, fmt.Errorf("food data: %w", err)
	}
	var p Pack
	if err := json.NewDecoder(z).Decode(&p); err != nil {
		return nil, fmt.Errorf("food data: %w", err)
	}
	fs := &Foods{Source: p.Source, byID: make(map[int]int, len(p.Foods)), list: make([]Food, 0, len(p.Foods))}
	for _, x := range p.Foods {
		// Who USDA buys a food for is no help in telling it from another.
		x.Name, _, _ = strings.Cut(x.Name, " (Includes foods for USDA")
		if len(x.Values) != len(p.Keys) {
			return nil, fmt.Errorf("food data: %d has %d values for %d nutrients", x.ID, len(x.Values), len(p.Keys))
		}
		f := Food{ID: x.ID, Name: x.Name, Per100g: Facts{}, Portions: x.Portions, words: words(x.Name)}
		for i, v := range x.Values {
			if v != nil {
				f.Per100g[p.Keys[i]] = *v
			}
		}
		fs.byID[f.ID] = len(fs.list)
		fs.list = append(fs.list, f)
	}
	return fs, nil
}

func (fs *Foods) Len() int { return len(fs.list) }

func (fs *Foods) Get(id int) (Food, bool) {
	i, ok := fs.byID[id]
	if !ok {
		return Food{}, false
	}
	return fs.list[i], true
}

// words splits a name for searching: lower case, and singular, so that "eggs"
// finds "Egg, whole".
func words(s string) []string {
	out := strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '%'
	})
	for i, w := range out {
		out[i] = singular(w)
	}
	return out
}

func singular(w string) string {
	switch {
	case len(w) > 4 && strings.HasSuffix(w, "ies"):
		return w[:len(w)-3] + "y"
	case len(w) > 4 && (strings.HasSuffix(w, "oes") || strings.HasSuffix(w, "shes") || strings.HasSuffix(w, "ches")):
		return w[:len(w)-2]
	case len(w) > 3 && strings.HasSuffix(w, "s") && !strings.HasSuffix(w, "ss") && !strings.HasSuffix(w, "us"):
		return w[:len(w)-1]
	}
	return w
}

// Search finds foods that have every word of the query, best first. The last
// word may be unfinished, as it is while someone types.
func (fs *Foods) Search(query string, limit int) []Food {
	q := words(query)
	if len(q) == 0 || limit <= 0 {
		return nil
	}
	type hit struct{ at, score int }
	var hits []hit
	for i := range fs.list {
		if s, ok := score(fs.list[i].words, q); ok {
			hits = append(hits, hit{i, s})
		}
	}
	slices.SortFunc(hits, func(a, b hit) int {
		if a.score != b.score {
			return b.score - a.score
		}
		return strings.Compare(fs.list[a.at].Name, fs.list[b.at].Name)
	})
	out := make([]Food, 0, min(limit, len(hits)))
	for _, h := range hits[:min(limit, len(hits))] {
		out = append(out, fs.list[h.at])
	}
	return out
}

// Matches is whether a name has every word of the query, as Search asks.
func Matches(name, query string) bool {
	q := words(query)
	_, ok := score(words(name), q)
	return ok && len(q) > 0
}

// score rates a match. USDA names go from general to particular ("Bananas,
// raw"), so words found early count for more, and a short name is the plainer
// food: "banana" should find the fruit before a banana pudding mix.
func score(name, q []string) (int, bool) {
	total := 0
	for k, w := range q {
		best := -1
		for at, n := range name {
			s := -1
			if n == w {
				s = 100
			} else if k == len(q)-1 && strings.HasPrefix(n, w) {
				s = 60
			}
			if s >= 0 {
				best = max(best, s-min(at, 10)*5)
			}
		}
		if best < 0 {
			return 0, false
		}
		total += best
	}
	if slices.Contains(name, "raw") {
		total += 8
	}
	if slices.Contains(name, "whole") { // the egg before its white, oats before their bran
		total += 20
	}
	return total - 2*min(len(name), 25), true
}
