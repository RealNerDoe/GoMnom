// SPDX-License-Identifier: MPL-2.0

// Command nutrition-build writes seed/nutrition.csv, the nutrition data
// bundled with GoMnom, from seed/nutrition-mapping.csv and the original
// source files. It is a maintainer tool; `make nutrition-data` downloads
// the sources and runs it.
//
// Sources (per 100 g):
//   - USDA FoodData Central, SR Legacy and Foundation Foods (CSV), public
//     domain (CC0 1.0): https://fdc.nal.usda.gov/download-datasets
//   - Max Rubner-Institut: Bundeslebensmittelschlüssel (BLS) 4.0 (XLSX),
//     CC BY 4.0: https://www.blsdb.de/download
//
// Matches of the kind "substitute" (another food with similar values) are
// written with the basis estimated, all others as official. Values from
// package labels or averages, for ingredients no source covers, come from
// seed/nutrition-extra.csv and are appended unchanged.
package main

import (
	"archive/zip"
	"encoding/csv"
	"encoding/xml"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
)

// nutrients in the column order of seed/nutrition.csv.
var nutrients = []string{"kcal", "protein", "fat", "saturated_fat", "carbs", "sugar", "fiber", "salt"}

// USDA nutrient IDs per nutrient, the first one found wins. Salt is
// computed from sodium (mg) × 2.5 / 1000. Carbohydrates are handled in
// usdaCarbs.
var usdaIDs = map[string][]string{
	"kcal":          {"1008", "2048", "2047"},
	"protein":       {"1003"},
	"fat":           {"1004"},
	"saturated_fat": {"1258"},
	"sugar":         {"2000", "1063"},
	"fiber":         {"1079"},
}

const (
	usdaSodium          = "1093"
	usdaCarbsDifference = "1005" // includes dietary fiber
	usdaCarbsSummation  = "1050" // sugars and starch, without fiber
)

// usdaCarbs returns available carbohydrates like the EU label and the BLS
// (without dietary fiber): by summation where USDA has it, otherwise "by
// difference" minus fiber. Without a fiber value the total is used; that
// overstates carbohydrates by the (unknown) fiber.
func usdaCarbs(raw map[string]float64) (float64, bool) {
	if v, ok := raw[usdaCarbsSummation]; ok {
		return v, true
	}
	total, ok := raw[usdaCarbsDifference]
	if !ok {
		return 0, false
	}
	if fiber, ok := raw["1079"]; ok {
		return max(0, total-fiber), true
	}
	return total, true
}

// BLS column codes per nutrient (the header starts with the code).
var blsCodes = map[string]string{
	"kcal": "ENERCC", "protein": "PROT625", "fat": "FAT", "saturated_fat": "FASAT",
	"carbs": "CHO", "sugar": "SUGAR", "fiber": "FIBT", "salt": "NACL",
}

type dataset struct {
	source string // shown as the source of the values, at most 80 characters
	refFmt string // checkable reference, %s is the food ID
	asOf   string
}

var datasets = map[string]dataset{
	"usda-sr": {"USDA FoodData Central (SR Legacy)", "FDC %s", "2018-04"},
	"usda-ff": {"USDA FoodData Central (Foundation Foods)", "FDC %s", "2026-10"},
	"bls":     {"Bundeslebensmittelschlüssel 4.0, Max Rubner-Institut (CC BY 4.0)", "BLS %s", "2025-12"},
}

type food struct {
	name   string
	values map[string]float64
}

func main() {
	mapping := flag.String("mapping", "seed/nutrition-mapping.csv", "mapping of ingredients to source foods")
	extra := flag.String("extra", "seed/nutrition-extra.csv", "rows with their own values, appended as they are")
	out := flag.String("out", "seed/nutrition.csv", "output file")
	sr := flag.String("usda-sr", "", "directory of the unpacked SR Legacy CSV download")
	ff := flag.String("usda-ff", "", "directory of the unpacked Foundation Foods CSV download")
	bls := flag.String("bls", "", "BLS 4.0 data file (BLS_4_0_Daten_2025_DE.xlsx)")
	flag.Parse()
	if err := run(*mapping, *extra, *out, map[string]string{"usda-sr": *sr, "usda-ff": *ff, "bls": *bls}); err != nil {
		fmt.Fprintln(os.Stderr, "nutrition-build:", err)
		os.Exit(1)
	}
}

type mapRow struct{ ingredient, dataset, foodID, match string }

func run(mappingPath, extraPath, outPath string, paths map[string]string) error {
	rows, err := readMapping(mappingPath)
	if err != nil {
		return err
	}
	extra, err := readExtra(extraPath, rows)
	if err != nil {
		return err
	}
	want := map[string]map[string]bool{}
	for _, r := range rows {
		if want[r.dataset] == nil {
			want[r.dataset] = map[string]bool{}
		}
		want[r.dataset][r.foodID] = true
	}
	foods := map[string]map[string]food{}
	for ds, ids := range want {
		if paths[ds] == "" {
			return fmt.Errorf("the mapping uses %s; pass its source with -%s", ds, ds)
		}
		var f map[string]food
		if ds == "bls" {
			f, err = readBLS(paths[ds], ids)
		} else {
			f, err = readUSDA(paths[ds], ids)
		}
		if err != nil {
			return fmt.Errorf("%s: %w", ds, err)
		}
		for id := range ids {
			if _, ok := f[id]; !ok {
				return fmt.Errorf("%s: food %s not found", ds, id)
			}
		}
		foods[ds] = f
	}
	fh, err := os.Create(outPath)
	if err != nil {
		return err
	}
	defer fh.Close()
	w := csv.NewWriter(fh)
	_ = w.Write(append(append([]string{"ingredient_id"}, nutrients...), "basis", "source", "source_ref", "as_of", "source_name"))
	for _, r := range rows {
		f := foods[r.dataset][r.foodID]
		ds := datasets[r.dataset]
		rec := []string{r.ingredient}
		for _, n := range nutrients {
			v, ok := f.values[n]
			if !ok {
				rec = append(rec, "")
				continue
			}
			rec = append(rec, strconv.FormatFloat(math.Round(v*1000)/1000, 'f', -1, 64))
		}
		basis := "official"
		if r.match == "substitute" {
			basis = "estimated"
		}
		rec = append(rec, basis, ds.source, fmt.Sprintf(ds.refFmt, r.foodID), ds.asOf, f.name)
		if err := w.Write(rec); err != nil {
			return err
		}
	}
	for _, rec := range extra {
		if err := w.Write(append(rec, "")); err != nil {
			return err
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return err
	}
	fmt.Printf("wrote %d ingredients to %s\n", len(rows)+len(extra), outPath)
	return fh.Close()
}

// readExtra reads rows in the column order of the output (without
// source_name); their ingredients must not be in the mapping.
func readExtra(path string, mapped []mapRow) ([][]string, error) {
	fh, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer fh.Close()
	recs, err := csv.NewReader(fh).ReadAll()
	if err != nil {
		return nil, err
	}
	want := strings.Join(append(append([]string{"ingredient_id"}, nutrients...), "basis", "source", "source_ref", "as_of"), ",")
	if len(recs) == 0 || strings.Join(recs[0], ",") != want {
		return nil, fmt.Errorf("%s: expected the header %s", path, want)
	}
	inMapping := map[string]bool{}
	for _, m := range mapped {
		inMapping[m.ingredient] = true
	}
	for i, r := range recs[1:] {
		if inMapping[r[0]] {
			return nil, fmt.Errorf("%s line %d: %s is also in the mapping", path, i+2, r[0])
		}
	}
	return recs[1:], nil
}

func readMapping(path string) ([]mapRow, error) {
	fh, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer fh.Close()
	recs, err := csv.NewReader(fh).ReadAll()
	if err != nil {
		return nil, err
	}
	if len(recs) < 2 || strings.Join(recs[0][:4], ",") != "ingredient_id,dataset,food_id,match" {
		return nil, errors.New("mapping: expected the header ingredient_id,dataset,food_id,match,note")
	}
	var rows []mapRow
	seen := map[string]bool{}
	for i, r := range recs[1:] {
		m := mapRow{r[0], r[1], r[2], r[3]}
		if _, ok := datasets[m.dataset]; !ok {
			return nil, fmt.Errorf("mapping line %d: unknown dataset %q", i+2, m.dataset)
		}
		switch m.match {
		case "exact", "close", "substitute":
		default:
			return nil, fmt.Errorf("mapping line %d: match must be exact, close or substitute", i+2)
		}
		if seen[m.ingredient] {
			return nil, fmt.Errorf("mapping line %d: %s appears twice", i+2, m.ingredient)
		}
		seen[m.ingredient] = true
		rows = append(rows, m)
	}
	return rows, nil
}

// readUSDA reads food.csv and food_nutrient.csv of a FoodData Central CSV
// download.
func readUSDA(dir string, ids map[string]bool) (map[string]food, error) {
	out := map[string]food{}
	if err := eachCSV(dir+"/food.csv", func(h map[string]int, r []string) {
		if id := r[h["fdc_id"]]; ids[id] {
			out[id] = food{name: r[h["description"]], values: map[string]float64{}}
		}
	}); err != nil {
		return nil, err
	}
	raw := map[string]map[string]float64{}
	if err := eachCSV(dir+"/food_nutrient.csv", func(h map[string]int, r []string) {
		id := r[h["fdc_id"]]
		if !ids[id] || r[h["amount"]] == "" {
			return
		}
		v, err := strconv.ParseFloat(r[h["amount"]], 64)
		if err != nil {
			return
		}
		if raw[id] == nil {
			raw[id] = map[string]float64{}
		}
		raw[id][r[h["nutrient_id"]]] = v
	}); err != nil {
		return nil, err
	}
	for id, f := range out {
		for n, nids := range usdaIDs {
			for _, nid := range nids {
				if v, ok := raw[id][nid]; ok {
					f.values[n] = v
					break
				}
			}
		}
		if c, ok := usdaCarbs(raw[id]); ok {
			f.values["carbs"] = c
		}
		if na, ok := raw[id][usdaSodium]; ok {
			f.values["salt"] = na * 2.5 / 1000
		}
	}
	return out, nil
}

func eachCSV(path string, fn func(header map[string]int, rec []string)) error {
	fh, err := os.Open(path)
	if err != nil {
		return err
	}
	defer fh.Close()
	r := csv.NewReader(fh)
	r.ReuseRecord = true
	head, err := r.Read()
	if err != nil {
		return err
	}
	h := map[string]int{}
	for i, c := range head {
		h[strings.TrimPrefix(c, "\ufeff")] = i
	}
	for {
		rec, err := r.Read()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		fn(h, rec)
	}
}

// readBLS reads the first sheet of the BLS workbook: column A is the BLS
// code, B the German name, then value columns whose header starts with
// the component code. "<LOD" and "TR" (below the limit of detection,
// traces) count as 0, "-" and empty cells as unknown.
func readBLS(path string, ids map[string]bool) (map[string]food, error) {
	rows, err := xlsxRows(path)
	if err != nil {
		return nil, err
	}
	if len(rows) < 2 {
		return nil, errors.New("no data rows")
	}
	col := map[string]int{}
	for i, c := range rows[0] {
		code, _, _ := strings.Cut(c, " ")
		for n, want := range blsCodes {
			// Each component has a value column ("FAT Fett [g/100g]") and
			// columns for its origin and reference.
			if code == want && strings.Contains(c, "[") {
				col[n] = i
			}
		}
	}
	if len(col) != len(blsCodes) {
		return nil, fmt.Errorf("found %d of %d nutrient columns", len(col), len(blsCodes))
	}
	out := map[string]food{}
	for _, r := range rows[1:] {
		if len(r) < 2 || !ids[r[0]] {
			continue
		}
		f := food{name: r[1], values: map[string]float64{}}
		for n, i := range col {
			if i >= len(r) {
				continue
			}
			s := strings.TrimSpace(r[i])
			switch s {
			case "", "-":
				continue
			case "<LOD", "TR":
				f.values[n] = 0
				continue
			}
			v, err := strconv.ParseFloat(strings.Replace(s, ",", ".", 1), 64)
			if err != nil {
				return nil, fmt.Errorf("%s, %s: %q is not a number", r[0], n, s)
			}
			f.values[n] = v
		}
		out[r[0]] = f
	}
	return out, nil
}

// xlsxRows returns the cells of the first worksheet as text.
func xlsxRows(path string) ([][]string, error) {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	var shared []string
	if f := zipFile(zr, "xl/sharedStrings.xml"); f != nil {
		if shared, err = sharedStrings(f); err != nil {
			return nil, err
		}
	}
	f := zipFile(zr, "xl/worksheets/sheet1.xml")
	if f == nil {
		return nil, errors.New("xl/worksheets/sheet1.xml missing")
	}
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	type cell struct {
		Ref  string `xml:"r,attr"`
		Type string `xml:"t,attr"`
		V    string `xml:"v"`
		Is   struct {
			T []string `xml:"t"`
		} `xml:"is"`
	}
	type row struct {
		Cells []cell `xml:"c"`
	}
	var rows [][]string
	dec := xml.NewDecoder(rc)
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return rows, nil
		}
		if err != nil {
			return nil, err
		}
		se, ok := tok.(xml.StartElement)
		if !ok || se.Name.Local != "row" {
			continue
		}
		var r row
		if err := dec.DecodeElement(&r, &se); err != nil {
			return nil, err
		}
		var out []string
		for _, c := range r.Cells {
			i := colIndex(c.Ref)
			for len(out) <= i {
				out = append(out, "")
			}
			switch c.Type {
			case "s":
				n, err := strconv.Atoi(c.V)
				if err != nil || n < 0 || n >= len(shared) {
					return nil, fmt.Errorf("cell %s: bad shared string %q", c.Ref, c.V)
				}
				out[i] = shared[n]
			case "inlineStr":
				out[i] = strings.Join(c.Is.T, "")
			default:
				out[i] = c.V
			}
		}
		rows = append(rows, out)
	}
}

func zipFile(zr *zip.ReadCloser, name string) *zip.File {
	for _, f := range zr.File {
		if f.Name == name {
			return f
		}
	}
	return nil
}

func sharedStrings(f *zip.File) ([]string, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	var sst struct {
		SI []struct {
			T string `xml:"t"`
			R []struct {
				T string `xml:"t"`
			} `xml:"r"`
		} `xml:"si"`
	}
	if err := xml.NewDecoder(rc).Decode(&sst); err != nil {
		return nil, err
	}
	out := make([]string, len(sst.SI))
	for i, si := range sst.SI {
		s := si.T
		for _, r := range si.R {
			s += r.T
		}
		out[i] = s
	}
	return out, nil
}

// colIndex turns the column letters of a cell reference ("AB12") into a
// zero-based index.
func colIndex(ref string) int {
	n := 0
	for _, ch := range ref {
		if ch < 'A' || ch > 'Z' {
			break
		}
		n = n*26 + int(ch-'A'+1)
	}
	return n - 1
}
