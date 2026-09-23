"""
Smoke test: real MCP handshake (initialize → tools/call) against the server
running on localhost:8080. Exits 0 on success, 1 on any failure.
"""
import asyncio
import sys

from mcp import ClientSession
from mcp.client.streamable_http import streamablehttp_client

SERVER_URL = "http://127.0.0.1:8080/mcp"


async def run() -> None:
    async with streamablehttp_client(SERVER_URL) as (read, write, _):
        async with ClientSession(read, write) as session:
            # MCP handshake: initialize
            await session.initialize()
            print("[smoke] initialize OK")

            # List tools
            tools = await session.list_tools()
            tool_names = [t.name for t in tools.tools]
            print(f"[smoke] tools/list OK: {tool_names}")
            assert "semantic_query" in tool_names, f"semantic_query not in {tool_names}"

            # tools/call
            result = await session.call_tool("semantic_query", {"query": "commission for Maria"})
            text = result.content[0].text
            print(f"[smoke] tools/call result: {text}")
            assert "1380.00" in text, f"Expected 1380.00 in result, got: {text!r}"

    print("[smoke] PASS")


if __name__ == "__main__":
    try:
        asyncio.run(run())
        sys.exit(0)
    except Exception as e:
        print(f"[smoke] FAIL: {e}", file=sys.stderr)
        sys.exit(1)
