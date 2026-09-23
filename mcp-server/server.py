import os
import re

import duckdb
import yaml
from mcp.server.fastmcp import FastMCP

MAPPING_FILE = os.environ.get("MAPPING_FILE", "/config/mapping.yaml")

mcp = FastMCP("attestor-mcp", host="0.0.0.0", port=8080)


def _load_mapping() -> dict:
    with open(MAPPING_FILE) as f:
        return yaml.safe_load(f)


def _match_concept(query: str, mapping: dict) -> tuple[str, dict] | None:
    q = query.lower()
    for name, concept in mapping["concepts"].items():
        # Match if any significant word from the concept name appears in the query
        words = [w for w in name.split("_") if w not in ("for", "the", "a", "an")]
        if any(w in q for w in words):
            return name, concept
    return None


def _extract_params(query: str, param_names: list[str]) -> list[str] | None:
    values = []
    for param in param_names:
        if param == "employee":
            # Extract name after "for "
            m = re.search(r"\bfor\s+([A-Za-z]+)", query, re.IGNORECASE)
            if m:
                values.append(m.group(1).strip())
            else:
                return None
        else:
            return None
    return values


@mcp.tool()
def semantic_query(query: str) -> str:
    """Execute a semantic query against the sales data."""
    mapping = _load_mapping()

    match = _match_concept(query, mapping)
    if match is None:
        return f"No concept found for query: {query!r}"

    concept_name, concept = match
    param_names: list[str] = concept.get("params", [])
    sql: str = concept["sql"].strip()

    if param_names:
        param_values = _extract_params(query, param_names)
        if param_values is None:
            return f"Could not extract params {param_names} from query: {query!r}"
    else:
        param_values = []

    con = duckdb.connect()
    try:
        rows = con.execute(sql, param_values).fetchall()
    finally:
        con.close()

    if not rows:
        return f"No results for query: {query!r}"

    row = rows[0]
    return f"{row[0]}: commission = {row[1]:.2f}"


if __name__ == "__main__":
    mcp.run(transport="streamable-http")
