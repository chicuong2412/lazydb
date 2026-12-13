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

PostgreSQL completion loads table, schema, and column names from the active database when you enter Query edit mode. Type to filter, or press **F3** or **Ctrl+Space** to open the list. Use **↑/↓** and **Enter** or **Tab** to insert. For example, `FROM us` suggests matching tables and `u.` in `SELECT u. FROM users AS u` suggests columns from `users`.

Column suggestions also appear after `SELECT` before you write a `FROM` clause. Once you type a table in `FROM` or `JOIN`, its columns are suggested without needing to pick the table from the list.

For optional [Postgres Language Server](https://pg-language-server.com/latest/manual_installation/) completion, install `postgres-language-server` on PATH and add this to `~/.config/lazydb/config.yml` (or `$XDG_CONFIG_HOME/lazydb/config.yml`):

```yaml
postgres_language_server: true
```

Launch LazyDB with `DATABASE_URL` set to a read-only connection for the same database. The language server uses its own connection settings; LazyDB does not pass saved profile credentials to it. **F3** or **Ctrl+Space** adds server suggestions to the built-in list. Update `DATABASE_URL` before launching when switching the server to a different database.

1. Press **a** to open the Add connection popup. Fill in the fields or enter a `postgresql://`, `mongodb://`, or `mongodb+srv://` URI. **Database** is optional; PostgreSQL uses `postgres` when no database is configured.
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
| `F3` / `Ctrl+Space` | Open PostgreSQL completion list while editing; **↑/↓** selects, **Enter** or **Tab** inserts, **Esc** closes |
| `v` then `h` / `j` / `k` / `l` or arrows | Select query text; **F5** runs the selection |
| `Enter` | Connect or select |
| `Tab` / `Shift+Tab` | Next / previous panel |
| `j` / `k` | Navigate sidebar or results |
| Arrow keys or `h` / `j` / `k` / `l` | Move selected cell in SQL results; scrolling follows it |
| `Ctrl+N` / `Ctrl+P` | Next / previous results page (`PgDn` / `PgUp` also work) |
| `Ctrl+F` / `Ctrl+L` / `p` | First page / last page / toggle 50 or 100 results per page |
| `F5` / `F6` / `Ctrl+C` | Run editor query / preview selected object / cancel |
| `F7` | Edit selected row or document as JSON in a popup |
| `s` | Put a top-100 query for the selected table or collection in Query and run it |
| `?` / `Esc` / `Ctrl+C` | Help / close dialog / quit when idle |

Query opens in Visual mode when focused or clicked. Press **i** to start typing, or **Esc** to clear the selection and navigate. To edit a URI-based profile, paste a replacement URI or press **Ctrl+U** on its URI field to switch to separate fields.

Drag across Query to select text with the mouse. **F5** runs the selection as one statement; with no selection, it runs the statement at the cursor.

On touch terminals, swipe inside Explorer or Results to scroll, or tap and drag the scrollbar. The SSH app (and tmux, if used) must forward mouse events. Apps that translate swipes to arrow keys can use the same keyboard navigation after focusing a pane.

Results pages start at 50 rows or documents. Tap `[‹]` or `[›]` to change page, or tap the size button to switch between 50 and 100. Pages browse results already loaded by the query; `-rows` controls the load limit.

Profiles live at `$XDG_CONFIG_HOME/lazydb/connections.json` (default `~/.config/lazydb/connections.json` on Linux). Passwords and URIs with driver options use the OS keyring. If secure storage is unavailable, LazyDB prompts on connect. Removing a profile only removes local settings and credentials.

### Edit records

1. Run a single-table PostgreSQL `SELECT *` or a MongoDB `find` without a projection with **F5**, or open an Explorer preview with **F6**. In Results, select a record and press **F7**. Type or paste directly in the JSON popup. Click to place the cursor or drag to select text. Joins, projected results, and aggregations stay read-only.
2. For PostgreSQL, keep all column names and use quoted PostgreSQL text values or `null` for SQL NULL. Example: `{"id":"42","name":"New name","note":null}`. Only changed columns are updated. For MongoDB, edit the full Extended JSON document and leave `_id` unchanged. Removing fields from the draft removes them from the document.
3. Press **F2** to review and **F2** again to confirm, or **Esc** to discard from the editor. LazyDB reruns the same query or preview after saving. If the record changed or disappeared since loading, rerun the query before editing again.

Press **F4** in the popup to edit the draft in Vim or Nano, then save the file and exit to return to the popup. Vim is the default external editor. To use Nano, create `$XDG_CONFIG_HOME/lazydb/config.yml` (default `~/.config/lazydb/config.yml`):

```yaml
editor: nano
```

Saving requires database write permission for the target. Use read-only accounts when you only need to browse. **F5** queries still run in read-only PostgreSQL transactions, and MongoDB aggregation write stages remain blocked. Default limits: 100 results (`-rows`), 1,000 ceiling (`-max-rows`), 5 seconds to connect, and 30 seconds per query.
# lazydb
