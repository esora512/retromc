package packethandler

import "testing"

func TestBotRecipes(t *testing.T) {
	if len(botRecipes) != len(recipePatterns) {
		have := map[string]bool{}
		for _, r := range botRecipes {
			have[r.Key] = true
		}
		for _, p := range recipePatterns {
			if !have[p.key] {
				t.Errorf("the server's crafting doesn't accept %q", p.key)
			}
		}
	}
	for _, c := range []struct {
		key   string
		id    int16
		count byte
		table bool
	}{
		{"planks", 5, 4, false}, {"sticks", 280, 4, false}, {"crafting_table", 58, 1, false},
		{"torches", 50, 4, false}, {"wooden_pickaxe", 270, 1, true}, {"stone_pickaxe", 274, 1, true},
		{"iron_sword", 267, 1, true}, {"chest", 54, 1, true}, {"furnace", 61, 1, true},
	} {
		r := recipeByKey(c.key)
		if r == nil {
			t.Errorf("%s: missing", c.key)
			continue
		}
		if r.Out.TypeId != c.id || r.Out.Count != c.count || r.Table != c.table {
			t.Errorf("%s: makes %d x%d (table %v), want %d x%d (table %v)", c.key, r.Out.TypeId, r.Out.Count, r.Table, c.id, c.count, c.table)
		}
	}
}
