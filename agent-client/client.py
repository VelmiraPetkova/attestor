"""
Agent client: polls mcp-server every 3 s with a FRESH TCP connection each time.
Fresh connection is intentional — when mcp-server is at replicas=0, the next
poll gets connection refused immediately rather than waiting for keepalive timeout.
"""
import asyncio
from datetime import datetime

from mcp import ClientSession
from mcp.client.streamable_http import streamablehttp_client

MCP_URL = "http://mcp-server:8080/mcp"
POLL_INTERVAL = 3


async def poll_once() -> str:
    # New streamablehttp_client context = new httpx.AsyncClient = fresh TCP connection
    async with streamablehttp_client(MCP_URL) as (read, write, _):
        async with ClientSession(read, write) as session:
            await session.initialize()
            result = await session.call_tool(
                "semantic_query", {"query": "commission for Maria"}
            )
            return result.content[0].text


async def main() -> None:
    while True:
        ts = datetime.now().strftime("%H:%M:%S")
        try:
            text = await poll_once()
            print(f"[{ts}]  ✓  {text}", flush=True)
        except Exception as e:
            # anyio wraps ConnectError inside ExceptionGroup — unwrap it
            inner: BaseException = e
            if hasattr(e, "exceptions") and e.exceptions:
                inner = e.exceptions[0]
            msg = str(inner)
            if "connect" in msg.lower() or "refused" in msg.lower() or "connection" in msg.lower():
                print(f"[{ts}]  ✗  connect: connection refused  (endpoint withdrawn)", flush=True)
            else:
                print(f"[{ts}]  ✗  {msg}", flush=True)
        await asyncio.sleep(POLL_INTERVAL)


if __name__ == "__main__":
    asyncio.run(main())
