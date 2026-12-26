# Inspecting retained logs

Start a trusted local service. In its actions choose **View Logs**, or use the same action in Service Details. The workspace dock opens below the service table. Drag the top edge or focus it and press an arrow key. Collapse, maximize, restore or close it using the right-hand controls. **View Logs** above the table reopens it. A manually chosen height is saved locally and constrained on smaller screens.

Use **All Services** or check several services in the selector. Individual service tabs can be pinned and closed. The dock keeps eight tabs, replacing the oldest unpinned tab first. If all are pinned, close one to keep a new tab. Unread dots indicate output from other open service tabs while viewing a single service. A split gives each side its own selection, scroll and search. Drag the separator or use the arrow keys. Both panes share one socket. Switching tabs reloads the selected history and may reset the scroll position.

The workspace **Logs** link opens a dedicated viewer. **Global Logs** in the sidebar includes workspace labels and a workspace selector. Use the search box to filter all retained data. Search is case-insensitive by default. **Aa** changes case sensitivity and `.*` enables Go regular expressions. The count and navigation arrows apply to loaded rows. Enter and Shift+Enter navigate matching rows. Up to 64 message matches per row are highlighted. A match in another field may only appear in details.

**More filters** combines time, existing request, trace and correlation IDs and, for one service, execution identity. The newest retained attempt appears first. An execution selection refers to that specific ID, including after a restart. The toolbar takes local dates and times. Log timestamps display UTC. Click a recognized ID to search that workspace across services and clear conflicting filters. Remove the chip to leave correlation mode. StackPilot never infers distributed traces.

Scrolling up turns off following. **Jump to Latest** restores following of loaded data. **Load older** pauses and loads the previous page. **Pause** freezes the view. The counter tracks incoming service messages before other filters. **Resume** replays retained output. Changing the filter starts a new view. **Clear View** clears the current pane locally. Changing scope or reloading can show the records again. No viewer action stops a process or deletes shared history.

## Collection and privacy

The server frames stdout and stderr separately. It handles fragmented UTF-8, CRLF, bare carriage returns and incomplete final lines. The stream is independent of level. Explicit JSON fields, common logfmt tokens and recognizable level prefixes determine level. Otherwise the viewer shows unknown. System records describe actual process changes or ingestion loss. Newlines delimit records, including stack frames and multi-line JSON. Ingestion timestamps and sequence numbers come from StackPilot. Source times are metadata.

Known sensitive keys are masked recursively, including passwords, tokens, authorization, API keys, cookies, secrets, session IDs and database URLs. Common plaintext assignments, bearer values, credential URLs, JWT patterns, the local API token and known sensitive environment values are masked before retention. ANSI controls are stripped. Valid structured output is re-encoded, so key order and whitespace may change. The inspector can expand nested fields and copy the message, JSON, sanitized original and IDs. The original means sanitized text. It never offers a raw stream.

Pattern matching can over-redact and miss secrets, including encoded, split, truncated, unusually named or multi-line credentials. Applications can print private data without any recognizable pattern. Avoid logging secrets and review exports before sharing. Treat all clients in the unlocked local session as trusted.

## Memory policy

History resides only in the backend's memory across browser reloads, reconnects and service launches. Deleting a service or workspace removes its retained entries. Stopping StackPilot clears everything except saved configuration and preferences. No log records are written to SQLite.

| Environment variable | Default | Range |
| --- | ---: | ---: |
| STACKPILOT_LOG_ENTRIES | 5,000 per service | 1–50,000 |
| STACKPILOT_LOG_SERVICE_MIB | 5 per service | 1–100 |
| STACKPILOT_LOG_GLOBAL_MIB | 100 overall | 1–512 |

Two FIFO indexes reference one immutable record. Count and estimated byte budgets evict the oldest affected entries, including earlier executions. Sizes charge retained strings and an allowance for structures. Process RSS also includes active pipes, queues, snapshots, transient serialization and runtime overhead. The 64 KiB line limit preserves a prefix and rolling suffix. Oversized records are flagged. Structured inspection is bounded to 32 levels. Metadata filters accept up to 512 bytes per value. See [backpressure](realtime-events.md) for ingestion and client budgets.

## Authenticated HTTP retrieval

Use GET under `/api/v1` with the usual bearer token.

| Path | Scope |
| --- | --- |
| /workspaces/{id}/logs | Members of this workspace |
| /services/{id}/logs | One persisted service |
| /logs | All local workspaces or the specified workspace_id |

Combine repeated `service_id` (up to 128 distinct values on collection routes), `execution_id`, `stream`, `level`, `request_id`, `trace_id`, `correlation_id`, `search`, `regex=true`, `case_sensitive=true`, and inclusive RFC 3339 `from` and `to`. Unknown filters, malformed patterns, invalid dates and conflicting cursors return 422. Missing IDs and scope mismatches return 404.

For example, request `/api/v1/logs?stream=stderr&limit=100`. Entries are chronological log envelopes. The default page holds up to 200 entries and the maximum is 1,000 or approximately 4 MiB of charged data. The initial page is the newest. Use `before=next_cursor` for older pages. For forward replay start at `after=through` from the initial page. Continue with `after=next_cursor` while has_more is true, then advance to through. Both cursors are exclusive. Always send the original instance_id on continuation. A changed instance returns 409. history_truncated reports eviction past the requested lower bound for the selected scope, conservatively before text and level filtering. Unrecoverable ingestion drops are also reported as system messages.

**Export Logs** sends the same scope and filters with `format=text`, `format=json` or `format=jsonl`. The backend streams the matching retained snapshot in sequence order without a page limit. Text includes UTC time, workspace, service, execution, stream and level. JSON and JSON Lines preserve event envelopes and sanitized structured text. The browser saves a bounded snapshot as a download. Pausing and clearing the local view do not restrict export. Set an explicit time range or execution if needed.

## Container logs

Running containers with log collection enabled use the same store, limits, redaction, search and export. `stdout` and `stderr` are separated. Containers with a TTY provide one `combined` stream. `source_timestamp` holds the time recorded by Docker, while the entry time records arrival. Each container run has its own execution ID. History is limited to 500 lines per connection, and lines already read are not repeated after a reconnect. Container state changes appear as system entries. See [Docker integration](docker-integration.md).
