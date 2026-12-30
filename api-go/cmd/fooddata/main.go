// Command fooddata makes internal/nutrition/usda.json.gz from USDA FoodData
// Central's CSV downloads (https://fdc.nal.usda.gov/download-datasets), unzipped:
//
//	go run ./cmd/fooddata <SR Legacy folder> <Foundation folder> internal/nutrition/usda.json.gz
//
// SR Legacy comes first because it is the fuller one: Foundation Foods is newer
// but has no figure for most vitamins in most foods. It adds foods.
package main

import (
	"compress/gzip"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"workout-tracker/internal/nutrition"
)

func main() {
	log.SetFlags(0)
	if len(os.Args) != 4 {
		log.Fatal("usage: fooddata <SR Legacy folder> <Foundation folder> <output>")
	}
	p := nutrition.Pack{Source: "USDA FoodData Central: " + filepath.Base(os.Args[1]) + ", " + filepath.Base(os.Args[2])}
	for _, n := range nutrition.Nutrients {
		p.Keys = append(p.Keys, n.Key)
	}
	for _, src := range []struct{ dir, list string }{{os.Args[1], "sr_legacy_food.csv"}, {os.Args[2], "foundation_food.csv"}} {
		foods, err := read(src.dir, src.list)
		if err != nil {
			log.Fatal(err)
		}
		log.Printf("%s: %d foods", src.list, len(foods))
		p.Foods = append(p.Foods, foods...)
	}
	if err := write(os.Args[3], p); err != nil {
		log.Fatal(err)
	}
}

func write(path string, p nutrition.Pack) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	z, _ := gzip.NewWriterLevel(f, gzip.BestCompression)
	return errors.Join(json.NewEncoder(z).Encode(p), z.Close(), f.Close())
}

func read(dir, list string) ([]nutrition.PackFood, error) {
	foods := map[int]*nutrition.PackFood{}
	if err := each(dir, list, func(r map[string]string) {
		foods[num(r["fdc_id"])] = &nutrition.PackFood{Values: make([]*float64, len(nutrition.Nutrients))}
	}); err != nil {
		return nil, err
	}
	if err := each(dir, "food.csv", func(r map[string]string) {
		if f := foods[num(r["fdc_id"])]; f != nil {
			f.ID, f.Name = num(r["fdc_id"]), strings.TrimSpace(r["description"])
		}
	}); err != nil {
		return nil, err
	}

	type place struct{ at, rank int }
	where := map[int]place{}
	for i, n := range nutrition.Nutrients {
		for rank, id := range n.USDA {
			where[id] = place{i, rank}
		}
	}
	ranks := map[[2]int]int{}
	if err := each(dir, "food_nutrient.csv", func(r map[string]string) {
		id := num(r["fdc_id"])
		f, w := foods[id], place{}
		w, ok := where[num(r["nutrient_id"])]
		v, err := strconv.ParseFloat(r["amount"], 64)
		if f == nil || !ok || err != nil || v < 0 {
			return
		}
		if had, seen := ranks[[2]int{id, w.at}]; seen && had <= w.rank {
			return
		}
		ranks[[2]int{id, w.at}] = w.rank
		f.Values[w.at] = &v
	}); err != nil {
		return nil, err
	}

	units := map[string]string{}
	if err := each(dir, "measure_unit.csv", func(r map[string]string) { units[r["id"]] = r["name"] }); err != nil {
		return nil, err
	}
	if err := each(dir, "food_portion.csv", func(r map[string]string) {
		f := foods[num(r["fdc_id"])]
		g, err := strconv.ParseFloat(r["gram_weight"], 64)
		if f == nil || err != nil || g <= 0 {
			return
		}
		if l := label(r, units); l != "" {
			f.Portions = append(f.Portions, nutrition.Portion{Label: l, Grams: math.Round(g*100) / 100})
		}
	}); err != nil {
		return nil, err
	}

	var out []nutrition.PackFood
	for _, f := range foods {
		// Without its energy a food cannot be logged.
		if f.Name != "" && f.Values[0] != nil {
			out = append(out, *f)
		}
	}
	slices.SortFunc(out, func(a, b nutrition.PackFood) int { return a.ID - b.ID })
	return out, nil
}

// label is a portion in words: "1 cup, chopped".
func label(r, units map[string]string) string {
	unit := units[r["measure_unit_id"]]
	if unit == "undetermined" {
		unit = ""
	}
	var parts []string
	for _, s := range []string{unit, r["portion_description"], r["modifier"]} {
		if s = strings.TrimSpace(s); s != "" {
			parts = append(parts, s)
		}
	}
	if len(parts) == 0 {
		return ""
	}
	n, err := strconv.ParseFloat(r["amount"], 64)
	if err != nil || n <= 0 {
		n = 1
	}
	return strconv.FormatFloat(n, 'f', -1, 64) + " " + strings.Join(parts, ", ")
}

func num(s string) int { n, _ := strconv.Atoi(s); return n }

func each(dir, name string, do func(map[string]string)) error {
	f, err := os.Open(filepath.Join(dir, name))
	if err != nil {
		return err
	}
	defer f.Close()
	c := csv.NewReader(f)
	c.FieldsPerRecord = -1
	head, err := c.Read()
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	head[0] = strings.Trim(strings.TrimPrefix(head[0], "\ufeff"), `"`)
	for {
		rec, err := c.Read()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		row := make(map[string]string, len(head))
		for i, h := range head {
			if i < len(rec) {
				row[h] = rec[i]
			}
		}
		do(row)
	}
}
