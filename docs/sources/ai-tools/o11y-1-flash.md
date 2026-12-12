---
title: Run observability workflows with O11y-1 Flash
menuTitle: O11y-1 Flash
description: Serve the O11y-1 Flash model and connect it to Grafana through the MCP server to run observability workflows.
keywords:
  - O11y-1 Flash
  - model
  - observability
  - MCP
  - agents
  - open-weight
weight: 50
_build:
  list: false
noindex: true
---

# Run observability workflows with O11y-1 Flash

{{< docs/private-preview product="O11y-1 Flash" >}}

O11y-1 Flash is a 27-billion-parameter open-weight model that helps observability agents figure out where to start: which services matter, which signals exist, and how to use them. It discovers data sources, creates and edits dashboards, queries telemetry, investigates incidents across multiple signals, interprets results, and recovers from tool errors. You serve it yourself and connect it to Grafana through the [open source Grafana MCP server](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/ai-tools/mcp/).

O11y-1 Flash is a LoRA fine-tune of Qwen3.8-27B trained on observability-agent trajectories that include tool calls, results, task steps, and visual evidence. It's released under the Apache 2.0 license.

O11y-1 Flash is designed for research and development. Grafana Cloud and bring-your-own-cloud deployments aren't part of this release. Grafana Assistant doesn't use this model.

## Before you begin

You need:

- Hardware that can serve a 27B-parameter model. The BF16 checkpoint is roughly 51 GB; an FP8 build drops that to about 29 GB.
- [vLLM](https://docs.vllm.ai/) 0.33.0 or later.
- The [open source Grafana MCP server](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/ai-tools/mcp/) and an MCP-compatible agent runtime.
- A Grafana instance (Grafana 9.0 or later) with a service account token scoped to the permissions your workflow requires.

## Get the model

Download the BF16 checkpoint from the [O11y-1 Flash model card on Hugging Face](https://huggingface.co/grafanalabs/o11y-1-flash). The model card has the full training details, benchmark results, and an FP8 serving variant that runs 25 to 28 percent faster at quality parity.

## Serve the model

Start vLLM with the reasoning and tool-call parsers enabled:

```bash
vllm serve grafanalabs/o11y-1-flash \
  --reasoning-parser qwen3 \
  --enable-auto-tool-choice --tool-call-parser qwen3_xml \
  --speculative-config '{"method": "qwen3_next_mtp", "num_speculative_tokens": 3}' \
  --max-model-len 262144 --enable-prefix-caching
```

The parser flags route reasoning and tool calls through the vLLM structured API fields instead of raw response text. Default sampling uses the model's `generation_config.json`: temperature 1.0, `top_p` 0.95, `top_k` 20.

O11y-1 Flash uses thinking mode by default at medium reasoning effort. For thinking controls, multi-modal request formats, and framework compatibility, refer to the [Qwen3.8-27B model card](https://huggingface.co/Qwen/Qwen3.8-27B).

## Connect to Grafana

Point the Grafana MCP server at your Grafana instance. With `uv` installed, a minimal client configuration looks like this:

```json
{
  "mcpServers": {
    "grafana": {
      "command": "uvx",
      "args": ["mcp-grafana"],
      "env": {
        "GRAFANA_URL": "https://your-grafana-instance",
        "GRAFANA_SERVICE_ACCOUNT_TOKEN": "<service-account-token>"
      }
    }
  }
}
```

This starts the MCP server. Your agent runtime also needs to be configured to use O11y-1 Flash as its model. For installation, available tools, and configuration options, refer to the [Grafana MCP server documentation](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/ai-tools/mcp/).

Use a narrowly scoped service account token. Grant only the permissions the workflow needs. Dashboard writes, incident updates, and other mutations should be authorized and reviewed by the surrounding system.

## Understand the limits

- O11y-1 Flash can produce incorrect queries, misinterpret telemetry, or draw unsupported conclusions. Validate its output.
- Tool calls and production-changing actions should be authorized outside the model.
- The model doesn't cover every Grafana product, data source, query language, or deployment configuration.
- It inherits limitations from Qwen3.8-27B and from the trajectories used for fine-tuning.
- Grafana Cloud and bring-your-own-cloud deployments aren't supported in this release.

## License

O11y-1 Flash is distributed under the [Apache License 2.0](https://www.apache.org/licenses/LICENSE-2.0). It's a fine-tune of [Qwen3.8-27B](https://huggingface.co/Qwen/Qwen3.8-27B). Refer to the [model card](https://huggingface.co/grafanalabs/o11y-1-flash) for the complete license text and attribution.
