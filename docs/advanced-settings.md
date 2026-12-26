# Advanced settings

The settings most people need are in [the manual](reference.md#configuration).
Everything else is here, with its default. A setting goes into
`~/.invokr/config.json` under the key shown (`agent.run_timeout` is
`{"agent": {"run_timeout": ...}}`); a variable wins over the file. `invokr config
--json` prints what is in effect. Lists in a variable are separated by commas,
maps are `KEY=value,KEY2=value2`.

## General

| Key | Default | Variable |
| --- | --- | --- |
| `profile` | | |
| `update_channel` | | `INVOKR_UPDATE_CHANNEL` |

## Provider

| Key | Default | Variable |
| --- | --- | --- |
| `provider.http_timeout` | `10m0s` | `INVOKR_PROVIDER_HTTP_TIMEOUT` |
| `provider.stall_timeout` | built in | `INVOKR_PROVIDER_STALL_TIMEOUT` |
| `provider.max_retries` | `2` | `INVOKR_PROVIDER_MAX_RETRIES` |
| `provider.pricing.prompt_per_1m` | `0` | `INVOKR_PRICING_PROMPT_PER_1M` |
| `provider.pricing.completion_per_1m` | `0` | `INVOKR_PRICING_COMPLETION_PER_1M` |
| `provider.pricing.cached_prompt_per_1m` | `0` | `INVOKR_PRICING_CACHED_PROMPT_PER_1M` |
| `provider.prompt_cache.enabled` | off | `INVOKR_PROMPT_CACHE` |
| `provider.prompt_cache.request_fields` | | |

## Agent

| Key | Default | Variable |
| --- | --- | --- |
| `agent.system_prompt` | built in | `INVOKR_SYSTEM_PROMPT` |
| `agent.summarizer_model` | | `INVOKR_SUMMARIZER_MODEL` |
| `agent.temperature` | `1` | `INVOKR_TEMPERATURE` |
| `agent.temperature_disabled` | off | `INVOKR_TEMPERATURE_DISABLED` |
| `agent.read_turn_weight` | `0.5` | `INVOKR_READ_TURN_WEIGHT` |
| `agent.hard_turn_multiplier` | `2` | `INVOKR_HARD_TURN_MULTIPLIER` |
| `agent.turn_extension` | `10` | `INVOKR_TURN_EXTENSION` |
| `agent.tool_quotas` | `web_fetch:8 web_search:5` | `INVOKR_TOOL_QUOTAS` |
| `agent.run_timeout` | none | `INVOKR_AGENT_RUN_TIMEOUT` |
| `agent.native_tool_calling` | on | `INVOKR_NATIVE_TOOL_CALLING` |
| `agent.native_tool_requests_disabled` | off | `INVOKR_NATIVE_TOOL_REQUESTS_DISABLED` |
| `agent.parallel_tool_calls_disabled` | off | `INVOKR_PARALLEL_TOOL_CALLS_DISABLED` |
| `agent.context_warning_percent` | `95` | `INVOKR_CONTEXT_WARNING_PERCENT` |
| `agent.context_compact_percent` | `99` | `INVOKR_CONTEXT_COMPACT_PERCENT` |
| `agent.max_session_tokens` | `0` | `INVOKR_AGENT_MAX_SESSION_TOKENS` |
| `agent.max_request_tokens` | `1500000` | `INVOKR_AGENT_MAX_REQUEST_TOKENS` |
| `agent.tool_result_max_tokens` | `4000` | `INVOKR_TOOL_RESULT_MAX_TOKENS` |
| `agent.tool_result_strategy` | `spill` | `INVOKR_TOOL_RESULT_STRATEGY` |
| `agent.tool_result_strategies` | `read:cap` | |

## Logging

| Key | Default | Variable |
| --- | --- | --- |
| `log.level` | `warn` | |
| `log.format` | `console` | |
| `log.output` | `stderr` | |
| `log.filter` | | |

## Memory

| Key | Default | Variable |
| --- | --- | --- |
| `memory.project_dir` | | `INVOKR_MEMORY_PROJECT_DIR` |
| `memory.zerfoo.enabled` | off | `INVOKR_MEMORY_ZERFOO_ENABLED` |
| `memory.zerfoo.embedding_model` | `Qwen/Qwen2.5-0.5B-Instruct-GGUF/Q8_0` | `INVOKR_MEMORY_ZERFOO_EMBEDDING_MODEL` |
| `memory.zerfoo.summarization_model` | `Qwen/Qwen2.5-1.5B-Instruct-GGUF/Q4_K_M` | `INVOKR_MEMORY_ZERFOO_SUMMARIZATION_MODEL` |
| `memory.zerfoo.embedding_path` | | `INVOKR_MEMORY_ZERFOO_EMBEDDING_PATH` |
| `memory.zerfoo.summarization_path` | | `INVOKR_MEMORY_ZERFOO_SUMMARIZATION_PATH` |
| `memory.zerfoo.embedding_dimensions` | `896` | `INVOKR_MEMORY_ZERFOO_EMBEDDING_DIMENSIONS` |
| `memory.zerfoo.max_summary_tokens` | `512` | `INVOKR_MEMORY_ZERFOO_MAX_SUMMARY_TOKENS` |
| `memory.zerfoo.max_raw_events_before_summary` | `12` | `INVOKR_MEMORY_ZERFOO_MAX_RAW_EVENTS_BEFORE_SUMMARY` |
| `memory.zerfoo.min_importance_to_store` | `0.35` | `INVOKR_MEMORY_ZERFOO_MIN_IMPORTANCE_TO_STORE` |
| `memory.zerfoo.request_timeout_ms` | `120000` | `INVOKR_MEMORY_ZERFOO_REQUEST_TIMEOUT_MS` |
| `memory.recall_gate.enabled` | off | `INVOKR_MEMORY_RECALL_GATE_ENABLED` |
| `memory.recall_gate.model` | | `INVOKR_MEMORY_RECALL_GATE_MODEL` |
| `memory.recall_gate.nothink_suffix` | `/no_think` | `INVOKR_MEMORY_RECALL_GATE_NOTHINK_SUFFIX` |
| `memory.recall_gate.max_queries` | `3` | `INVOKR_MEMORY_RECALL_GATE_MAX_QUERIES` |
| `memory.recall_gate.per_query_limit` | `5` | `INVOKR_MEMORY_RECALL_GATE_PER_QUERY_LIMIT` |
| `memory.recall_gate.max_hits` | `8` | `INVOKR_MEMORY_RECALL_GATE_MAX_HITS` |
| `memory.recall_gate.budget_chars` | `2000` | `INVOKR_MEMORY_RECALL_GATE_BUDGET_CHARS` |
| `memory.recall_gate.min_message_chars` | `12` | `INVOKR_MEMORY_RECALL_GATE_MIN_MESSAGE_CHARS` |
| `memory.recall_gate.timeout_ms` | `10000` | `INVOKR_MEMORY_RECALL_GATE_TIMEOUT_MS` |
| `memory.forgetting.enabled` | off | `INVOKR_MEMORY_FORGETTING_ENABLED` |
| `memory.forgetting.half_life_days` | `14` | `INVOKR_MEMORY_FORGETTING_HALF_LIFE_DAYS` |
| `memory.forgetting.min_retention` | `0.15` | `INVOKR_MEMORY_FORGETTING_MIN_RETENTION` |
| `memory.forgetting.reinforcement_factor` | `1.5` | `INVOKR_MEMORY_FORGETTING_REINFORCEMENT_FACTOR` |
| `memory.forgetting.max_strength` | `10` | `INVOKR_MEMORY_FORGETTING_MAX_STRENGTH` |
| `memory.forgetting.purge_after_days` | `0` | `INVOKR_MEMORY_FORGETTING_PURGE_AFTER_DAYS` |
| `memory.forgetting.raw_event_retention_days` | `7` | `INVOKR_MEMORY_FORGETTING_RAW_EVENT_RETENTION_DAYS` |
| `memory.forgetting.exempt_kinds` | `preference profile doc` | `INVOKR_MEMORY_FORGETTING_EXEMPT_KINDS` |
| `memory.disable_session_titles` | off | `INVOKR_MEMORY_DISABLE_SESSION_TITLES` |

## Workspace

| Key | Default | Variable |
| --- | --- | --- |
| `workspace.root` | the current folder | `INVOKR_WORKSPACE_ROOT` |
| `workspace.allow_hidden_paths` | off | `INVOKR_WORKSPACE_ALLOW_HIDDEN_PATHS` |

## Toolbox

| Key | Default | Variable |
| --- | --- | --- |
| `toolbox.dir` | `~/.invokr/toolbox` | `INVOKR_TOOLBOX_DIR` |
| `toolbox.go_bin` | `go` | `INVOKR_GO_BIN` |
| `toolbox.node_bin` | `node` | `INVOKR_NODE_BIN` |
| `toolbox.python_bin` | `python3` | `INVOKR_PYTHON_BIN` |
| `toolbox.venv_dir` | | `INVOKR_TOOLBOX_VENV_DIR` |
| `toolbox.isolate_env` | on | `INVOKR_TOOLBOX_ISOLATE_ENV` |
| `toolbox.env` | | `INVOKR_TOOLBOX_ENV` |
| `toolbox.go_cache_dir` | `/tmp/invokr-go-cache` | `INVOKR_GO_CACHE_DIR` |
| `toolbox.python_pip_args` | `install --only-binary=:all: -r` | |
| `toolbox.max_output_bytes` | `1000000` | `INVOKR_TOOLBOX_MAX_OUTPUT_BYTES` |
| `toolbox.browser_agent_state` | | `INVOKR_BROWSER_AGENT_STATE` |
| `toolbox.tokf_disabled` | off | |
| `toolbox.tokf_bin` | `tokf` | `INVOKR_TOKF_BIN` |
| `toolbox.tokf_home` | | `INVOKR_TOKF_HOME` |
| `toolbox.allow_unsandboxed` | off | `INVOKR_TOOLBOX_ALLOW_UNSANDBOXED` |
| `toolbox.memory_limit_bytes` | `2147483648` | `INVOKR_TOOLBOX_MEMORY_LIMIT_BYTES` |
| `toolbox.exec_timeout_ms` | `60000` | `INVOKR_TOOLBOX_EXEC_TIMEOUT_MS` |
| `toolbox.max_limit_timeout_ms` | `600000` | `INVOKR_TOOLBOX_MAX_LIMIT_TIMEOUT_MS` |
| `toolbox.max_limit_memory_bytes` | `8589934592` | `INVOKR_TOOLBOX_MAX_LIMIT_MEMORY_BYTES` |
| `toolbox.max_limit_output_bytes` | `16777216` | `INVOKR_TOOLBOX_MAX_LIMIT_OUTPUT_BYTES` |
| `toolbox.package_allow` | | `INVOKR_TOOLBOX_PKG_ALLOW` |
| `toolbox.package_deny` | | `INVOKR_TOOLBOX_PKG_DENY` |
| `toolbox.package_index_url` | `https://pypi.org/simple` | `INVOKR_TOOLBOX_PACKAGE_INDEX_URL` |
| `toolbox.package_metadata_url` | `https://pypi.org/pypi/%s/json` | `INVOKR_TOOLBOX_PACKAGE_METADATA_URL` |
| `toolbox.package_index_hosts` | `pypi.org` | `INVOKR_TOOLBOX_PACKAGE_INDEX_HOSTS` |
| `toolbox.package_artifact_hosts` | `files.pythonhosted.org` | `INVOKR_TOOLBOX_PACKAGE_ARTIFACT_HOSTS` |
| `toolbox.release_cooldown_days` | `14` | `INVOKR_TOOLBOX_RELEASE_COOLDOWN_DAYS` |

## Tools

| Key | Default | Variable |
| --- | --- | --- |
| `tools.todo_disabled` | off | `INVOKR_TODO_DISABLED` |
| `tools.core` | | `INVOKR_CORE_TOOLS` |
| `tools.tmux_host_server` | off | `INVOKR_TMUX_HOST_SERVER` |

## Skills

| Key | Default | Variable |
| --- | --- | --- |
| `skills.dir` | `~/.invokr/skills` | `INVOKR_SKILLS_DIR` |
| `skills.hubs` | `invokr-agent/skills-hub` | `INVOKR_SKILLS_HUBS` |
| `skills.hub_cache_dir` | `~/.invokr/hubs` | `INVOKR_SKILLS_HUB_CACHE_DIR` |

## Subagents

| Key | Default | Variable |
| --- | --- | --- |
| `agents.dir` | `~/.invokr/agents` | |

## Shell

| Key | Default | Variable |
| --- | --- | --- |
| `shell.enabled` | on | `INVOKR_SHELL_ENABLED` |
| `shell.allow_write_commands` | off | `INVOKR_SHELL_ALLOW_WRITE_COMMANDS` |
| `shell.allow_network_commands` | off | `INVOKR_SHELL_ALLOW_NETWORK_COMMANDS` |
| `shell.auto_network` | off | `INVOKR_SHELL_AUTO_NETWORK` |
| `shell.allow_any_command` | off | `INVOKR_SHELL_ALLOW_ANY_COMMAND` |
| `shell.isolate_env` | on | `INVOKR_SHELL_ISOLATE_ENV` |

## Web search and fetch

| Key | Default | Variable |
| --- | --- | --- |
| `web_search.disabled` | off | `INVOKR_WEB_SEARCH_DISABLED` |
| `web_search.providers` | `searxng` | `INVOKR_WEB_SEARCH_PROVIDERS` |
| `web_search.custom_http.endpoint` | | `INVOKR_WEB_SEARCH_CUSTOM_HTTP_ENDPOINT` |
| `web_search.custom_http.method` | `GET` | `INVOKR_WEB_SEARCH_CUSTOM_HTTP_METHOD` |
| `web_search.custom_http.headers_env` | | `INVOKR_WEB_SEARCH_CUSTOM_HTTP_HEADERS_ENV` |
| `web_search.custom_http.query_param` | `q` | `INVOKR_WEB_SEARCH_CUSTOM_HTTP_QUERY_PARAM` |
| `web_search.custom_http.mappings` | `published_at:$.date results:$.items score:$.score snippet:$.snippet title:$.title url:$.link` | `INVOKR_WEB_SEARCH_CUSTOM_HTTP_MAPPINGS` |
| `web_search.searxng.endpoint` | | `INVOKR_WEB_SEARCH_SEARXNG_ENDPOINT` |
| `web_search.searxng.image` | `searxng/searxng:latest` | `INVOKR_WEB_SEARCH_SEARXNG_IMAGE` |
| `web_search.searxng.port` | `8888` | `INVOKR_WEB_SEARCH_SEARXNG_PORT` |
| `web_search.searxng.engine` | `docker` | `INVOKR_WEB_SEARCH_SEARXNG_ENGINE` |
| `web_search.cache_dir` | `.invokr/cache/web_search` | `INVOKR_WEB_SEARCH_CACHE_DIR` |
| `web_search.allow_sensitive` | off | `INVOKR_WEB_SEARCH_ALLOW_SENSITIVE` |
| `web_search.sensitive_terms` | | `INVOKR_WEB_SEARCH_SENSITIVE_TERMS` |
| `web_search.private_hosts` | | `INVOKR_WEB_SEARCH_PRIVATE_HOSTS` |
| `web_search.allow_private_hosts` | off | `INVOKR_WEB_FETCH_ALLOW_PRIVATE_HOSTS` |
| `web_search.private_repo_names` | | `INVOKR_WEB_SEARCH_PRIVATE_REPO_NAMES` |

## Code interpreter

| Key | Default | Variable |
| --- | --- | --- |
| `code_interpreter.backend` | `process` | `INVOKR_CODE_INTERPRETER_BACKEND` |
| `code_interpreter.python_bin` | `python3` | `INVOKR_CODE_INTERPRETER_PYTHON_BIN` |
| `code_interpreter.session_dir` | `~/.invokr/code_interpreter` | `INVOKR_CODE_INTERPRETER_SESSION_DIR` |
| `code_interpreter.default_timeout_ms` | `30000` | `INVOKR_CODE_INTERPRETER_DEFAULT_TIMEOUT_MS` |
| `code_interpreter.max_timeout_ms` | `120000` | `INVOKR_CODE_INTERPRETER_MAX_TIMEOUT_MS` |
| `code_interpreter.max_output_bytes` | `100000` | `INVOKR_CODE_INTERPRETER_MAX_OUTPUT_BYTES` |
| `code_interpreter.max_artifact_bytes` | `26214400` | `INVOKR_CODE_INTERPRETER_MAX_ARTIFACT_BYTES` |
| `code_interpreter.memory_limit_bytes` | `536870912` | `INVOKR_CODE_INTERPRETER_MEMORY_LIMIT_BYTES` |
| `code_interpreter.container_engine` | | `INVOKR_CODE_INTERPRETER_CONTAINER_ENGINE` |
| `code_interpreter.container_image` | `python:3.12-slim` | `INVOKR_CODE_INTERPRETER_CONTAINER_IMAGE` |
| `code_interpreter.container_cpus` | | `INVOKR_CODE_INTERPRETER_CONTAINER_CPUS` |
| `code_interpreter.container_network` | off | `INVOKR_CODE_INTERPRETER_CONTAINER_NETWORK` |
| `code_interpreter.auto_network` | off | `INVOKR_CODE_INTERPRETER_AUTO_NETWORK` |
| `code_interpreter.allow_env` | off | `INVOKR_CODE_INTERPRETER_ALLOW_ENV` |

## Docker sandbox

| Key | Default | Variable |
| --- | --- | --- |
| `sandbox.enabled` | off | `INVOKR_SANDBOX` |
| `sandbox.image` | | `INVOKR_SANDBOX_IMAGE` |
| `sandbox.engine` | `docker` | `INVOKR_SANDBOX_ENGINE` |

## Approvals

| Key | Default | Variable |
| --- | --- | --- |
| `approvals.standing_grants_disabled` | off | |
| `approvals.grants_file` | `~/.invokr/grants.json` | |

## Relay

| Key | Default | Variable |
| --- | --- | --- |
| `relay.chat_follows_mode` | off | `INVOKR_RELAY_CHAT_FOLLOWS_MODE` |

## Language servers

| Key | Default | Variable |
| --- | --- | --- |
| `lsp.enabled` | on | `INVOKR_LSP_ENABLED` |
| `lsp.servers` | | |

## Screen

| Key | Default | Variable |
| --- | --- | --- |
| `ui.colors` | | |
| `ui.syntax_theme` | | `INVOKR_SYNTAX_THEME` |
