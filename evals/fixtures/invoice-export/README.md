# Invoice export fixture

This loopback-only Blood application exercises the browser, HTTP, SQLite and saved-page readback steps in `scenario.json`. Use synthetic identifiers and a dedicated database. Each successful submission replaces the previous export.

From this directory, run the tests and start the server.

```sh
blood test
blood run -- --database ../../../.scratch/invoice-export.sqlite
```

The package links to the system SQLite library (`winsqlite3` on Windows). Both scenarios use `http://127.0.0.1:18991`. Use `--port 0` for an ephemeral port during isolated HTTP checks. The `popup.json` case intentionally opens a second tab to exercise the recorder's single-tab boundary.
