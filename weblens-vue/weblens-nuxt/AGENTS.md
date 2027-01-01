# weblens-nuxt

The web client: a Vue 3 single page app on Nuxt 3 without SSR. Pinia stores in `stores/`, components by size in `components/atom`, `molecule` and `organism`.

- Build the UI from the existing atoms, not from raw `<button>` and `<input>`: `WeblensButton`, `WeblensInput`, `WeblensCheckbox`, `ProgressSquare`, `Divider`.
- A button with only an icon is a `WeblensButton` with `type="light"`, `:square-size` and the icon in the slot, see `components/molecule/FileEventGroup.vue`.
- Give `WeblensButton` a handler that returns its promise. The button is disabled while it runs, and shows `errorText` if it fails. It does not see an error that the handler catches.
- Import components by path. Nuxt only knows them with the folder in front, like `AtomLoader`.
- Stores with a default export (`confirm`, `files`, `location`, `tags`, `websocket`) need an import, the others do not.
- Pages come from `pages/`. Nuxt does not use `main.ts` and `router/index.ts`.
- Call the API with `useWeblensAPI()`. `@ethanrous/weblens-api` is a link to `api/ts` in this repo, `just swag` rebuilds it. A new group of routes also needs a line in `api/ts/AllApi.ts`.
- Requests for a file that can be in a share need the share ID: `getShareID` of the files store, or `accessShareID` of a `WeblensMedia`.
- Read and write URL parameters with `getQueryParam`, `setQueryParam` and `queryFlag` of the location store. `navigateTo` ignores a call while another navigation is running.
- `towerInfo` is empty while the server does not answer, and `app.vue` closes the page until it does. State that has to survive this belongs in a store, like `restoreCode`.
- Many stores hold their data in a `shallowRef`. After a change inside of it, call `triggerRef` or assign a new value.
- Only `stores/websocket.ts` opens a websocket. Its events are in `types/websocket.ts` and handled in `api/websocketHandlers.ts`, which puts them into a store for the pages. Both sides have to match, see `routers/api/v1/websocket/AGENTS.md`.
- Do not poll the server. Load once, and load again after an event or when the websocket is open again, see `pages/settings/backups.vue`.
- Subscribe with `SubToFolder` and `SubToTask`. They also subscribe again after the connection was lost.
- The "Shared" page and the tag pages are not folders and get no events. Call `refreshPageWithoutFolder` after a change.
- The remotes store has a server twice if the two servers back up each other: with the role `core` if this server backs it up, and with `backup` if it backs up this server.
- `pages/settings.vue` has the list of the settings pages, with the permission that each one needs.
- Use `PortablePath` for paths, and `WLError` to get the message of the server from a failed request.
- `mediaTypes` in `types/weblensMedia.ts` repeats the displayable types of `models/media/media_type.go`. Change both.
- Build with `pnpm generate`. It compresses the scripts and styles in place, and the server sends every `.js` and `.css` as gzip. The `{{.Title}}` placeholders in `nuxt.config.ts` are filled by the server (`routers/web`).
- Check with `pnpm lint` (prettier, `tsc`, eslint). `tsc` does not check `.vue` files. There are no unit tests, only Playwright in `e2e/`.
