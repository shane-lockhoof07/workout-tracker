// Package nutrition holds the food data built into the app, and the arithmetic
// on it: nutrients, amounts and search. It knows nothing of users or storage.
package nutrition

import (
	"math"
	"slices"
)

// Nutrient is one thing the app tracks. Amounts are always in Unit.
type Nutrient struct {
	Key   string `json:"key"`
	Name  string `json:"name"`
	Unit  string `json:"unit"` // kcal, g, mg or ug
	Group string `json:"group"`
	// USDA lists the ids FoodData Central has it under, best first: its newer
	// foods give energy, fat and sugar under other ids than the older ones.
	USDA []int `json:"-"`
}

// Nutrients is every nutrient, in the order pages show them. Keys are stored in
// diaries, so one may be added but never renamed or given another unit.
var Nutrients = []Nutrient{
	{"energy", "Energy", "kcal", "Energy", []int{1008, 2048, 2047}},
	{"protein", "Protein", "g", "Macros", []int{1003}},
	{"carbs", "Carbohydrate", "g", "Macros", []int{1005, 1050}},
	{"fat", "Fat", "g", "Macros", []int{1004, 1085}},
	{"fiber", "Fiber", "g", "Carbohydrates", []int{1079, 2033}},
	{"sugar", "Sugars", "g", "Carbohydrates", []int{2000, 1063}},
	{"added_sugar", "Added sugars", "g", "Carbohydrates", nil}, // only on labels: USDA's whole foods have no figure
	{"starch", "Starch", "g", "Carbohydrates", []int{1009}},
	{"saturated", "Saturated fat", "g", "Fats", []int{1258}},
	{"monounsaturated", "Monounsaturated fat", "g", "Fats", []int{1292}},
	{"polyunsaturated", "Polyunsaturated fat", "g", "Fats", []int{1293}},
	{"trans", "Trans fat", "g", "Fats", []int{1257}},
	{"cholesterol", "Cholesterol", "mg", "Fats", []int{1253}},
	{"ala", "Omega-3 ALA", "g", "Fats", []int{1404}},
	{"epa", "Omega-3 EPA", "g", "Fats", []int{1278}},
	{"dha", "Omega-3 DHA", "g", "Fats", []int{1272}},
	{"vitamin_a", "Vitamin A", "ug", "Vitamins", []int{1106}},
	{"thiamin", "Thiamin (B1)", "mg", "Vitamins", []int{1165}},
	{"riboflavin", "Riboflavin (B2)", "mg", "Vitamins", []int{1166}},
	{"niacin", "Niacin (B3)", "mg", "Vitamins", []int{1167}},
	{"pantothenic", "Pantothenic acid (B5)", "mg", "Vitamins", []int{1170}},
	{"b6", "Vitamin B6", "mg", "Vitamins", []int{1175}},
	{"folate", "Folate", "ug", "Vitamins", []int{1190}},
	{"b12", "Vitamin B12", "ug", "Vitamins", []int{1178}},
	{"choline", "Choline", "mg", "Vitamins", []int{1180}},
	{"vitamin_c", "Vitamin C", "mg", "Vitamins", []int{1162}},
	{"vitamin_d", "Vitamin D", "ug", "Vitamins", []int{1114}},
	{"vitamin_e", "Vitamin E", "mg", "Vitamins", []int{1109}},
	{"vitamin_k", "Vitamin K", "ug", "Vitamins", []int{1185}},
	{"calcium", "Calcium", "mg", "Minerals", []int{1087}},
	{"copper", "Copper", "mg", "Minerals", []int{1098}},
	{"iodine", "Iodine", "ug", "Minerals", []int{1100}},
	{"iron", "Iron", "mg", "Minerals", []int{1089}},
	{"magnesium", "Magnesium", "mg", "Minerals", []int{1090}},
	{"manganese", "Manganese", "mg", "Minerals", []int{1101}},
	{"phosphorus", "Phosphorus", "mg", "Minerals", []int{1091}},
	{"potassium", "Potassium", "mg", "Minerals", []int{1092}},
	{"selenium", "Selenium", "ug", "Minerals", []int{1103}},
	{"sodium", "Sodium", "mg", "Minerals", []int{1093}},
	{"zinc", "Zinc", "mg", "Minerals", []int{1095}},
	{"histidine", "Histidine", "g", "Amino acids", []int{1221}},
	{"isoleucine", "Isoleucine", "g", "Amino acids", []int{1212}},
	{"leucine", "Leucine", "g", "Amino acids", []int{1213}},
	{"lysine", "Lysine", "g", "Amino acids", []int{1214}},
	{"methionine", "Methionine", "g", "Amino acids", []int{1215}},
	{"cystine", "Cystine", "g", "Amino acids", []int{1216}},
	{"phenylalanine", "Phenylalanine", "g", "Amino acids", []int{1217}},
	{"tyrosine", "Tyrosine", "g", "Amino acids", []int{1218}},
	{"threonine", "Threonine", "g", "Amino acids", []int{1211}},
	{"tryptophan", "Tryptophan", "g", "Amino acids", []int{1210}},
	{"valine", "Valine", "g", "Amino acids", []int{1219}},
	{"water", "Water", "g", "Other", []int{1051}},
	{"caffeine", "Caffeine", "mg", "Other", []int{1057}},
	{"alcohol", "Alcohol", "g", "Other", []int{1018}},
}

// Facts is an amount for each nutrient key. A nutrient that is not there is
// unknown, which is not the same as none of it.
type Facts map[string]float64

// Part is some grams of a food, whose facts are per 100 g.
type Part struct {
	Per100g Facts
	Grams   float64
	// Partial are nutrients whose figure leaves something out, as a recipe's can.
	Partial []string
}

// Total is the nutrients of several foods together.
type Total struct {
	Facts Facts `json:"facts"`
	// Unknown is, for each nutrient some of the foods have no figure for, how
	// many. The true total is then at least the one given.
	Unknown map[string]int `json:"unknown,omitempty"`
}

// Sum adds foods up. A nutrient none of them has a figure for is left out of
// Facts altogether.
func Sum(parts []Part) Total {
	t := Total{Facts: Facts{}, Unknown: map[string]int{}}
	for _, n := range Nutrients {
		for _, p := range parts {
			if p.Grams <= 0 {
				continue
			}
			if v, ok := p.Per100g[n.Key]; ok && !math.IsNaN(v) {
				t.Facts[n.Key] += v * p.Grams / 100
				if slices.Contains(p.Partial, n.Key) {
					t.Unknown[n.Key]++
				}
			} else {
				t.Unknown[n.Key]++
			}
		}
	}
	return t
}
