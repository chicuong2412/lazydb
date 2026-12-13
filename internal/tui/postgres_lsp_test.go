package tui

import (
	"fmt"
	"strings"
	"testing"
)

func TestPostgresLanguageServerCompletion(t *testing.T) {
	var input, output strings.Builder
	for _, body := range []string{
		`{"jsonrpc":"2.0","id":1,"result":{"capabilities":{"completionProvider":{}}}}`,
		`{"jsonrpc":"2.0","method":"textDocument/publishDiagnostics","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"result":{"items":[{"label":"name","textEdit":{"range":{"start":{"line":0,"character":4},"end":{"line":0,"character":5}},"newText":"name"}},{"label":"unsafe edit","textEdit":{"range":{"start":{"line":0,"character":2},"end":{"line":1,"character":0}},"newText":"other"}}]}}`,
	} {
		fmt.Fprintf(&input, "Content-Length: %d\r\n\r\n%s", len(body), body)
	}
	text := "😀u.n"
	items, err := readPostgresCompletions(&output, strings.NewReader(input.String()), t.TempDir(), text, len(text))
	if err != nil || len(items) != 1 || items[0].text != "name" || items[0].replace != 1 {
		t.Fatalf("expected one safe column edit replacing n: %#v, %v", items, err)
	}
	for _, want := range []string{`"method":"initialize"`, `"method":"textDocument/didOpen"`, `"method":"textDocument/completion"`, `"position":{"line":0,"character":5}`} {
		if !strings.Contains(output.String(), want) {
			t.Errorf("missing %s in LSP requests: %s", want, output.String())
		}
	}
}
