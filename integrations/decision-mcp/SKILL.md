---
name: decision-mcp
description: Fixed-option decisions with a confidence per field (text and images) through the MCP tools decide and decide_image of the local decision server. Use for classification, yes/no checks, ratings, priorities and counts instead of free-text answers.
---

# Decisions with confidence

The MCP server `decision` offers two tools backed by llama-server's decision mode (`/v1/decision`):

- `decide`: answer a schema for one or many texts (`contexts`, or `text`).
- `decide_image`: answer a schema for images (file paths below `/workspace`, `http(s)://` or `data:` URLs);
  `separate: true` gives one result per image.

The answer is not generated. Each field's allowed values are scored, so the result always matches the schema, and
every field comes back with `probability`, `margin` (top-1 minus top-2) and `entropy`.

## Schema

```json
{
  "category": {"type": "enum", "choices": ["bug", "feature", "question", "unknown"], "description": "What kind of request is this?"},
  "urgent":   {"type": "boolean", "description": "Does it need handling today?"},
  "effort":   {"type": "integer", "minimum": 1, "maximum": 5, "description": "Effort from 1 (trivial) to 5 (large)."}
}
```

- Phrase each `description` as the question to answer.
- Offer an `unknown` choice (or `"nullable": true`) when the input may not answer it.
- Pass `min_probability` (e.g. 0.8) or `min_margin`: uncertain fields are listed in `abstained`. Escalate those
  instead of trusting them.
- It cannot read free text out of an image (OCR); use a normal chat answer for that.

The server files (`decision-mcp.mjs`) live next to this file; DockWeave registers the MCP entry.
