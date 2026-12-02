package store

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
)

// TestReadsMatchPython opens a copy of a database the Python app made, as the
// Go app does at start-up, then reads every table and requires exactly what
// the Python models read (tools/parity/dump_tables.py). It proves both that
// the store reads Python's rows faithfully and that opening the database
// changes none of them.
//
//	CAFFEINE_FIXTURE=fixture.db CAFFEINE_FIXTURE_DUMP=fixture.json go test ./internal/store -run ReadsMatchPython
func TestReadsMatchPython(t *testing.T) {
	src, dumpPath := os.Getenv("CAFFEINE_FIXTURE"), os.Getenv("CAFFEINE_FIXTURE_DUMP")
	if src == "" || dumpPath == "" {
		t.Skip("CAFFEINE_FIXTURE and CAFFEINE_FIXTURE_DUMP are not set")
	}
	db := filepath.Join(t.TempDir(), "copy.db")
	copyFile(t, src, db)
	ctx := context.Background()
	st, err := Open(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	got, err := dumpTables(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(dumpPath)
	if err != nil {
		t.Fatal(err)
	}
	var want map[string][]map[string]any
	if err := json.Unmarshal(b, &want); err != nil {
		t.Fatal(err)
	}
	gb, _ := json.Marshal(got)
	var gotJSON map[string][]map[string]any
	_ = json.Unmarshal(gb, &gotJSON)
	compared := 0
	for table, rows := range want {
		g := gotJSON[table]
		if len(g) != len(rows) {
			t.Errorf("%s: %d rows, want %d", table, len(g), len(rows))
			continue
		}
		for i := range rows {
			for col, wv := range rows[i] {
				compared++
				if gv, ok := g[i][col]; !ok || !reflect.DeepEqual(gv, wv) {
					t.Errorf("%s row %d %s: got %#v, want %#v", table, i, col, g[i][col], wv)
				}
			}
			for col := range g[i] {
				if _, ok := rows[i][col]; !ok {
					t.Errorf("%s: Go reads a column %s that Python does not", table, col)
				}
			}
		}
	}
	t.Logf("%d values compared across %d tables", compared, len(want))
}

func copyFile(t *testing.T, src, dst string) {
	t.Helper()
	in, err := os.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, in); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
}

func ts(t Time) any {
	if t.IsZero() {
		return nil
	}
	return t.UTC().Format(timeLayout)
}

func str(p *string) any {
	if p == nil {
		return nil
	}
	return *p
}

func num(p *int) any {
	if p == nil {
		return nil
	}
	return *p
}

func boolp(p *bool) any {
	if p == nil {
		return nil
	}
	return *p
}

type row = map[string]any

// dumpTables reads every table through the store's readers, in the shape
// dump_tables.py writes.
func dumpTables(ctx context.Context, st *Store) (map[string][]row, error) {
	out := map[string][]row{}
	read := func(table, cols, order string, conv func(scanner) (row, error)) error {
		rows, err := st.db.QueryContext(ctx, fmt.Sprintf("SELECT %s FROM %s ORDER BY %s", cols, table, order))
		if err != nil {
			return err
		}
		defer rows.Close()
		out[table] = []row{}
		for rows.Next() {
			r, err := conv(rows)
			if err != nil {
				return fmt.Errorf("%s: %w", table, err)
			}
			out[table] = append(out[table], r)
		}
		return rows.Err()
	}
	steps := []error{
		read("user", UserColumns, "id", func(r scanner) (row, error) {
			u, err := ScanUser(r)
			return row{"id": u.ID, "display_name": str(u.DisplayName), "created_at": ts(u.CreatedAt),
				"created_by": str(u.CreatedBy), "one_off": u.OneOff, "last_active_at": ts(u.LastActiveAt)}, err
		}),
		read("saveddrink", SavedDrinkColumns, "user_id", func(r scanner) (row, error) {
			d, err := ScanSavedDrink(r)
			return row{"user_id": d.UserID, "base_id": d.BaseID, "temp": d.Temp, "size": str(d.Size), "milk": str(d.Milk),
				"strength": d.Strength, "sweetener": d.Sweetener, "length": str(d.Length), "shots": num(d.Shots),
				"own_cup": d.OwnCup, "notes": str(d.Notes), "drink_name": str(d.DrinkName), "updated_at": ts(d.UpdatedAt)}, err
		}),
		read("grouporder", OrderColumns, "id", func(r scanner) (row, error) {
			o, err := ScanOrder(r)
			return row{"id": o.ID, "owner_id": o.OwnerID, "kind": o.Kind, "status": o.Status,
				"owner_excluded_at": ts(o.OwnerExcludedAt), "created_at": ts(o.CreatedAt), "closed_at": ts(o.ClosedAt),
				"code": str(o.Code), "previous_code": str(o.PreviousCode), "joins_close_at": ts(o.JoinsCloseAt),
				"max_drinks": o.MaxDrinks, "name": str(o.Name), "location": str(o.Location),
				"status_message": str(o.StatusMessage), "status_at": ts(o.StatusAt)}, err
		}),
		read("orderitem", OrderItemColumns, "order_id, target_user_id", func(r scanner) (row, error) {
			i, err := ScanOrderItem(r)
			return row{"order_id": i.OrderID, "target_user_id": i.TargetUserID, "added_at": ts(i.AddedAt),
				"location": str(i.Location), "joined_by": str(i.JoinedBy), "base_id": str(i.BaseID), "temp": str(i.Temp),
				"size": str(i.Size), "milk": str(i.Milk), "strength": str(i.Strength), "sweetener": str(i.Sweetener),
				"length": str(i.Length), "shots": num(i.Shots), "own_cup": boolp(i.OwnCup), "notes": str(i.Notes),
				"drink_name": str(i.DrinkName), "drink_fixed": i.DrinkFixed}, err
		}),
		read("placename", PlaceNameColumns, `"key"`, func(r scanner) (row, error) {
			p, err := ScanPlaceName(r)
			return row{"key": p.Key, "name": p.Name, "uses": p.Uses, "last_used_at": ts(p.LastUsedAt)}, err
		}),
		read("round", RoundColumns, "id", func(r scanner) (row, error) {
			x, err := ScanRound(r)
			return row{"id": x.ID, "placed_at": ts(x.PlacedAt), "drink_count": x.DrinkCount, "owner_id": str(x.OwnerID)}, err
		}),
		read("rounddrink", RoundDrinkColumns, "id", func(r scanner) (row, error) {
			d, err := ScanRoundDrink(r)
			return row{"id": d.ID, "round_id": d.RoundID, "user_id": str(d.UserID), "base_id": d.BaseID, "temp": d.Temp,
				"size": str(d.Size), "milk": str(d.Milk), "strength": d.Strength, "sweetener": d.Sweetener,
				"length": str(d.Length), "shots": num(d.Shots), "own_cup": d.OwnCup, "has_notes": d.HasNotes, "guest": d.Guest}, err
		}),
		read("drinkchange", DrinkChangeColumns, "id", func(r scanner) (row, error) {
			d, err := ScanDrinkChange(r)
			return row{"id": d.ID, "user_id": d.UserID, "changed_at": ts(d.ChangedAt), "changed_by": str(d.ChangedBy),
				"base_id": d.BaseID, "temp": d.Temp, "size": str(d.Size), "milk": str(d.Milk), "strength": d.Strength,
				"sweetener": d.Sweetener, "length": str(d.Length), "shots": num(d.Shots), "own_cup": d.OwnCup,
				"drink_name": str(d.DrinkName)}, err
		}),
	}
	for _, err := range steps {
		if err != nil {
			return nil, err
		}
	}
	// Python sorts by the key's values; SQLite's ORDER BY uses the same
	// binary order for these ASCII ids, but say so rather than assume it.
	sort.SliceStable(out["placename"], func(i, j int) bool {
		return out["placename"][i]["key"].(string) < out["placename"][j]["key"].(string)
	})
	return out, nil
}
