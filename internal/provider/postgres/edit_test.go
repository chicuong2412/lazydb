package postgres

import "testing"

func TestEditableTable(t *testing.T) {
	for _, tc := range []struct{ query, table string }{
		{`SELECT * FROM customers WHERE id = 42 ORDER BY id LIMIT 5;`, "customers"},
		{` select * from "My Schema"."Order Items"; `, `"My Schema"."Order Items"`},
		{`SELECT id FROM customers`, ""},
		{`SELECT * FROM customers JOIN orders ON true`, ""},
		{`SELECT * FROM customers, orders`, ""},
		{`SELECT * FROM customers WHERE id = 1 UNION SELECT * FROM archived`, ""},
		{`SELECT * FROM (SELECT * FROM customers) AS t`, ""},
	} {
		if table, _ := editableTable(tc.query); table != tc.table {
			t.Errorf("%q: got %q, want %q", tc.query, table, tc.table)
		}
	}
}

func TestParseRowRequiresExactColumnSet(t *testing.T) {
	id := "42"
	original := map[string]*string{"id": &id, "note": nil}
	row, err := parseRow(`{"note":"","id":"42"}`, original)
	if err != nil || row["note"] == nil || *row["note"] != "" {
		t.Fatalf("empty string must differ from SQL NULL: %v, %v", row, err)
	}
	for _, draft := range []string{
		`{"id":"42"}`,
		`{"id":"42","note":null,"note":"duplicate"}`,
		`{"id":"42","other":null}`,
		`{"id":42,"note":null}`,
		`{"id":"42","note":null} {}`,
	} {
		if _, err := parseRow(draft, original); err == nil {
			t.Errorf("accepted invalid row: %s", draft)
		}
	}
}
