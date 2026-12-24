# Wire protocol and local interfaces

This is wire version 3, the protocol the daemon speaks since D75
(post-quantum signatures, a hybrid key exchange and SHA-384). See [Design](DESIGN.md)
for the rules and [Decisions](DECISIONS.md) for changes made during
implementation. The design cites these sections as "PROTOCOL n".

- [Conventions](protocol/00-conventions.md), [record header](protocol/01-record-header.md), and [receiving a record](protocol/02-receiving-a-record.md)
- [Log entry](protocol/03-log-entry.md), [pull](protocol/04a-format.md), and [join](protocol/05-join.md)
- [MCP tools](protocol/06a-golden-file.md), [local API and CLI](protocol/07-local-api-and-cli.md), [schema](protocol/08-schema.md), and [golden vectors](protocol/09-golden-vectors.md)
- [Attachments](protocol/10a-transfer.md) and [secrets](protocol/10d-secrets.md)

## Sections

Every section is a page under [protocol/](protocol/); read the page of the
section you change, not the whole protocol. The table says what each page
covers and which packages it is about.

| Section | Page | What it covers | Packages |
|---|---|---|---|
| 0. Conventions | [00-conventions.md](protocol/00-conventions.md) | Keys, node ids, hashes, domains, encodings and the limits every section uses | internal/core |
| 1. Record header | [01-record-header.md](protocol/01-record-header.md) | The fields of a record header and what each means | internal/core |
| 2. Receiving a record | [02-receiving-a-record.md](protocol/02-receiving-a-record.md) | The wire object and the checks a record must pass, in order, with codes | internal/core, internal/store |
| 3. Log entry | [03-log-entry.md](protocol/03-log-entry.md) | The fields of a room log entry, its kinds and its signing | internal/core, internal/members |
| 4a. Pull: format | [04a-format.md](protocol/04a-format.md) | The pull request, the response and the summary exchange (4.1 to 4.3) | internal/wire, internal/node, internal/peer |
| 4b. Pull: server | [04b-server.md](protocol/04b-server.md) | Server order, status codes, timing and limits, and dial-back (4.4 to 4.7) | internal/wire, internal/node, internal/peer |
| 5. Join | [05-join.md](protocol/05-join.md) | The invite token, the join requests and their states | internal/wire, internal/node, internal/peer, internal/core |
| 6a. MCP tools: golden file | [06a-golden-file.md](protocol/06a-golden-file.md) | The seven tool definitions as the server writes them, and the server instructions | internal/mcpshim |
| 6b. MCP tools: behaviour | [06b-behaviour.md](protocol/06b-behaviour.md) | What each tool does through the local API and what the results carry | internal/mcpshim |
| 7. Local API and CLI | [07-local-api-and-cli.md](protocol/07-local-api-and-cli.md) | The socket, the calls, the error codes and the CLI syntax | internal/localapi, cmd/a2p2, internal/node |
| 8. Schema | [08-schema.md](protocol/08-schema.md) | The database schema: versions, the last step and every table | internal/store |
| 9. Golden vectors | [09-golden-vectors.md](protocol/09-golden-vectors.md) | Fixed test keys and the vectors the decoder tests check | internal/core |
| 10a. Attachments: transfer | [10a-transfer.md](protocol/10a-transfer.md) | The header commitment, the manifest, the file route, wants in the pull response, and upload and carry | internal/core, internal/peer, internal/node |
| 10b. Attachments: tools | [10b-tools.md](protocol/10b-tools.md) | The local API and CLI and the MCP tools for files | internal/localapi, cmd/a2p2, internal/mcpshim |
| 10c. Attachments: storage | [10c-storage.md](protocol/10c-storage.md) | Where bytes live, names and schema, threats, tests and the implementation's properties | internal/store, internal/node |
| 10d. Secrets: the route | [10d-secrets.md](protocol/10d-secrets.md) | `GET` and `PUT /p/v3/secret/...`: who may be answered and the uniform refusal | internal/peer, internal/node |
