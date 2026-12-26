# Changelog

## Unreleased, breaking

The release body carries this text verbatim:

```text
Breaking: recall's HTTP endpoints moved. /mcp is now /api and
/mcp/internal is now /api/internal; the old paths are no longer served.
Update every MCP_REC_URL from http://localhost:47669/mcp to
http://localhost:47669/api (keep your port if you changed it), then restart
the processes that read it. New setting apiallowmemories (default false):
/api refuses the memories namespace unless it is true. Rename the
recall.yaml key safetools_internal to safeToolsInternal: the old
spelling is not read and the default internal list applies.
```

- The old paths answer `410 Gone` with the body
  `recall moved to /api and /api/internal; update MCP_REC_URL`, and the server
  logs one warning per old path.
- A CLI command (`export`, `import`, `prune`) whose connection fails while
  `MCP_REC_URL` still ends in `/mcp` adds a line saying so; the URL is not
  rewritten.
- While `apiallowmemories` is `false`, `/api` also refuses `recall`,
  `remember`, `forget`, `export_records` and `import_records`, even when
  `safetools` lists them.
- A name in `safetools` or `safeToolsInternal` that matches no tool logs one
  warning.
- `prune_records` is never served on `/api`, even when `safetools` lists it;
  listing it logs one warning. Run it through stdio, `/api/internal` or the
  `prune` CLI command.
- While `apiallowmemories` is `false`, `update_in_recall` on `/api` also
  refuses a rename whose `new_key` names a memories record.

Decided by
[0018-MADR-serve-http-endpoints-on-api.md](docs/decisions/0018-MADR-serve-http-endpoints-on-api.md).
