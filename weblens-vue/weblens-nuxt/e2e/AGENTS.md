# Playwright tests

Browser tests against the built frontend and a real server.

- Use them for important user flows. Test backend logic in Go.
- Add to an existing spec file. Create one only for a feature that fits nowhere.
- Import `test` and `expect` from `./fixtures`. Each test then gets its own server, database and `admin` user. The `login` fixture signs in.
- Prepare data with the `api` fixture and its helpers (`createUser`, `createFolderWithFile`), and use the browser only for what the test is about.
- Buttons in different parts of the page can have the same name. Search inside of `#filebrowser-container`, `#file-context-menu`, `#global-left-sidebar` or `.fullscreen-modal`. Files are `[id^="file-card-"]`.
- Photos and documents for uploads are in `images/testMedia/`.
- The start of the test title names the database. Titles have to differ in their first 58 characters, also across spec files.
- A test has 10 seconds, `test.slow()` triples that. Do not give assertions their own timeout without a specific reason.
- `setup.spec.ts` does not run, `playwright.config.ts` ignores it.
- Run from the root of the repo with `./scripts/test-playwright.bash`. It takes `--grep 'title'`, `--filter file.spec.ts` and `--headed`. With `--lazy` it reuses the last builds, so leave that out after a change of the code.
- Outside of CI, a run stops at the first test that fails twice.
- `_build/logs/playwright/` has the logs of the server and the browser console for each test, `_build/playwright/test-results/` the screenshots and traces.
