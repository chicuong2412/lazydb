package mongodb

import "testing"

func TestEditableCollection(t *testing.T) {
	for _, tc := range []struct{ command, collection string }{
		{`{"find":"users","filter":{"active":true},"limit":5}`, "users"},
		{`{"find":"users","projection":{"active":1}}`, ""},
		{`{"aggregate":"users","pipeline":[],"cursor":{}}`, ""},
		{`{"find":"users","returnKey":true}`, ""},
	} {
		command, err := parseCommand(tc.command, 100)
		if err != nil {
			t.Fatal(err)
		}
		if got := editableCollection(command); got != tc.collection {
			t.Errorf("%s: got %q, want %q", tc.command, got, tc.collection)
		}
	}
}
