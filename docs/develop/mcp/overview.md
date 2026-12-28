---
sidebar_position: 1
title: MCP Overview
sidebar_label: Overview
slug: /mcp_overview
sidebar_custom_props:
  categoryIcon: LucideBookOpen
---

# MCP Overview

Model Context Protocol (MCP) lets AI applications discover and call tools exposed by an MCP server. 瀚海明微 supports both sides of this integration:

| Goal | 瀚海明微's role | Start here |
| --- | --- | --- |
| Call 瀚海明微 retrieval, dataset, and chat-listing tools from another application | MCP server | [Use 瀚海明微 as an MCP Server](./use_hanhai_mingwei_as_mcp_server.md) |
| Use tools from another system in a 瀚海明微 Agent | MCP client | [Connect an External MCP Server to 瀚海明微](./connect_an_external_mcp_to_hanhai_mingwei.md) |

## Use 瀚海明微 as an MCP server

The Go API server exposes 瀚海明微 tools directly at its built-in MCP endpoint.

```text
External MCP client
        ↓ MCP request
Go API server: /api/v1/mcp or optional MCP listener
        ↓
瀚海明微 services (datasets, chats, retrieval)
```

Use the built-in `POST /api/v1/mcp` route, or enable the optional listener when you need a separate `/mcp` endpoint or legacy SSE. Both are owned by the Go API process and call 瀚海明微 services directly.

See [Use 瀚海明微 as an MCP Server](./use_hanhai_mingwei_as_mcp_server.md) for endpoints and authentication, [瀚海明微 MCP Tools](./mcp_tools.md) for the registered tools, and [瀚海明微 MCP Client Examples](./mcp_client_example.md) for requests.

## Connect an external MCP server to 瀚海明微

瀚海明微 can also connect to third-party or self-hosted MCP servers. Their tools become available to 瀚海明微 Agents.

```text
External MCP server → 瀚海明微 Agent → tool invocation
```

See [Connect an External MCP Server to 瀚海明微](./connect_an_external_mcp_to_hanhai_mingwei.md) for supported transports, connection requirements, and an example.
