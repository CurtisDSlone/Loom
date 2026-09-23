package recipes

// file-kw: catalog load recipes directory yaml stem duplicate name

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Catalog is every recipe under recipes/, by name.
type Catalog struct {
	ByName map[string]*Recipe
	Order  []string // names in file order
}

// Find returns a recipe by name.
func (c *Catalog) Find(name string) (*Recipe, bool) {
	r, ok := c.ByName[name]
	return r, ok
}

// Names returns every loaded recipe name, sorted.
func (c *Catalog) Names() []string { return c.Order }

// LoadCatalog reads every *.yaml and *.yml under <root>/recipes.
//
// A file with an error is left out of the catalog but its problems are returned, so one broken
// recipe never hides the others.
func LoadCatalog(root string) (*Catalog, Problems) {
	var ps Problems
	cat := &Catalog{ByName: map[string]*Recipe{}}
	dir := filepath.Join(root, "recipes")

	entries, err := os.ReadDir(dir)
	if err != nil {
		ps.Errorf("recipes/", 0, "cannot read the recipes directory: %v", err)
		return cat, ps
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(e.Name()))
		if ext == ".yaml" || ext == ".yml" {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)

	stems := map[string]string{}
	for _, name := range names {
		stem := strings.TrimSuffix(name, filepath.Ext(name))
		rel := "recipes/" + name
		// a.yaml and a.yml would both claim the name `a`, and which one ran would depend on the
		// order the directory happened to list them in.
		if first, dup := stems[stem]; dup {
			ps.Errorf(rel, 0, "%q and %q both define the recipe %q", first, name, stem)
			continue
		}
		stems[stem] = name

		text, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			ps.Errorf(rel, 0, "cannot read the file: %v", err)
			continue
		}
		r, rps := LoadRecipe(root, rel, stem, string(text))
		ps = append(ps, rps...)
		if r != nil {
			cat.ByName[r.Name] = r
			cat.Order = append(cat.Order, r.Name)
		}
	}
	sort.Strings(cat.Order)
	return cat, ps
}
