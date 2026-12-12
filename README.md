# LazyDB

Terminal client for PostgreSQL and MongoDB. Browse tables or collections, run queries, and inspect results.

## Install on Linux

```sh
curl -fsSL https://github.com/chicuong2412/lazydb/releases/latest/download/install.sh | sh
```

The installer detects x86-64 or ARM64, verifies the latest release archive against `SHA256SUMS`, and installs to `~/.local/bin` without `sudo`. If it adds that directory to your PATH, open a new terminal to run `lazydb`. Rerun the installer to upgrade.

## Build from source

Requires Go 1.26+.

```sh
make build
./lazydb
```

## Usage

1. Press **a** to add a profile. Fill in the fields or enter a `postgresql://`, `mongodb://`, or `mongodb+srv://` URI. **Database** is optional; PostgreSQL uses `postgres` when no database is configured.
2. Press **F2** to test the form and **Enter** to save. Select the saved profile and press **Enter** to connect.
3. Click a database or press **Enter** to expand it. PostgreSQL groups tables by schema; expand a table to see its columns and types. MongoDB shows collections. Click or press **Enter** again to collapse a branch, or use **←** / **→**. The header shows which database queries target.
4. Highlight a table or collection and press **F6** to preview up to 100 rows or documents without changing the query editor. Preview order is unspecified. For a custom query, press **Tab** to reach the editor and **F5** to run.

PostgreSQL highlights SQL syntax and runs one statement at a time. Put the cursor inside a statement (or just after its `;`) and press **F5**. Semicolons inside quoted values, identifiers, dollar-quoted strings, or comments do not split statements. Typing `;` alone does not execute anything. MongoDB accepts Extended JSON commands with `find` or `aggregate` as the first field:

```json
{"find":"users","filter":{"active":true},"limit":100}
```

```json
{"aggregate":"users","pipeline":[{"$match":{"active":true}}],"cursor":{}}
```

| Key | Action |
| --- | --- |
| `a` / `E` / `d` | Add / edit / remove local profile |
| `t` / `R` | Test selected profile / refresh objects |
| `e` / `q` / `r` | Focus Explorer / Query / Results |
| `Ctrl+E` / `Ctrl+Q` / `Ctrl+R` | Toggle Explorer / expand Query / expand Results |
| `i` / `Esc` | Edit query / return to navigation |
| `v` then `h` / `j` / `k` / `l` or arrows | Select query text; **F5** runs the selection |
| `Enter` | Connect or select |
| `Tab` / `Shift+Tab` | Next / previous panel |
| `j` / `k` | Navigate sidebar or results |
| Arrow keys or `h` / `j` / `k` / `l` | Move selected cell in SQL results; scrolling follows it |
| `Ctrl+N` / `Ctrl+P` | Next / previous results page (`PgDn` / `PgUp` also work) |
| `Ctrl+F` / `Ctrl+L` / `p` | First page / last page / toggle 50 or 100 results per page |
| `F5` / `F6` / `Ctrl+C` | Run editor query / preview selected object / cancel |
| `s` | Put a top-100 query for the selected table or collection in Query and run it |
| `?` / `Esc` / `Ctrl+C` | Help / close dialog / quit when idle |

Query opens in Visual mode when focused or clicked. Press **i** to start typing, or **Esc** to clear the selection and navigate. To edit a URI-based profile, paste a replacement URI or press **Ctrl+U** on its URI field to switch to separate fields.

Drag across Query to select text with the mouse. **F5** runs the selection as one statement; with no selection, it runs the statement at the cursor.

On touch terminals, swipe inside Explorer or Results to scroll, or tap and drag the scrollbar. The SSH app (and tmux, if used) must forward mouse events. Apps that translate swipes to arrow keys can use the same keyboard navigation after focusing a pane.

Results pages start at 50 rows or documents. Tap `[‹]` or `[›]` to change page, or tap the size button to switch between 50 and 100. Pages browse results already loaded by the query; `-rows` controls the load limit.

Profiles live at `$XDG_CONFIG_HOME/lazydb/connections.json` (default `~/.config/lazydb/connections.json` on Linux). Passwords and URIs with driver options use the OS keyring. If secure storage is unavailable, LazyDB prompts on connect. Removing a profile only removes local settings and credentials.

Use read-only database accounts. LazyDB starts PostgreSQL queries in read-only transactions and blocks MongoDB aggregation write stages. Default limits: 100 results (`-rows`), 1,000 ceiling (`-max-rows`), 5 seconds to connect, and 30 seconds per query.
# lazydb
