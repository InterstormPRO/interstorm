# Spike 0.2 — the shape of a tool call in a provider stream

**Status:** done. The findings below are the ones the shipped loop is built on
(`services/agent-runner/internal/chatloop`), so this note is a record of what was
verified rather than a plan.

**Question:** can `agent_type=chat` run a tool loop over streaming HTTP alone, with
no SDK on either side, for both wire formats Interstorm PRO offers (`llm_provider=openai` and
`anthropic`)?

**Answer:** yes. The two protocols differ in where the arguments live, but both
deliver a complete `(id, name, arguments)` triple before the turn ends, which is all
the loop needs.

## OpenAI-compatible (`chat/completions`, `stream: true`)

- A tool call arrives as `choices[].delta.tool_calls[]`, an array because a model may
  ask for several calls in one turn. Each entry carries a `index` that is the only
  stable identity of the call across chunks — the `id` and the `function.name` are
  normally sent **once**, on the first chunk of that index, and are absent afterwards.
- `function.arguments` is a **string**, streamed in fragments. It is not JSON until
  the last fragment lands, so parsing per chunk always fails; the loop concatenates
  and decodes once the stream ends.
- `finish_reason` is `tool_calls`, not `stop`. Some compatible servers (vLLM, Ollama,
  OpenRouter) are sloppy about it — the loop treats a non-empty tool-call set as the
  signal and keeps `finish_reason` only for logging.
- An empty or malformed `arguments` is answered with `{}` rather than an error: a
  tool with no parameters is legal and models do send an empty string.
- `usage` arrives in a final chunk whose `choices` array is empty.

## Anthropic (`/v1/messages`, `stream: true`)

- A tool call is a **content block** of type `tool_use`, opened by
  `content_block_start` carrying `id` and `name`, filled by `input_json_delta`
  events whose `partial_json` fragments are positional (no key), and closed by
  `content_block_stop`. Fragments are collected per `index` and decoded at the stop,
  so the same "assemble then parse" rule applies — the difference is only that the
  name is complete from the start.
- Text arrives as `content_block_delta` / `text_delta`; text and tool blocks can be
  interleaved in one answer, and their order is `index` order.
- `message_delta` carries `stop_reason: tool_use` plus the output token count;
  `message_start` carries the input token count.
- Anthropic requires consecutive `tool_result` blocks to be **merged into one user
  message**; sending them as separate messages is rejected. `toAnthropicMessages`
  does this merge, and it is the only per-provider quirk the loop itself carries.

## What the loop does with it

- Providers are selected by `llm_provider` (`NewProvider`); `base_url` keeps
  OpenAI-compatible endpoints working, which is why the OpenAI path is the general
  one and Anthropic is the special case.
- One iteration = build messages → stream → if tool calls, execute each through the
  tool registry → append results → stream again. Caps: 12 iterations per turn, 60 s
  per tool call, 300 s per turn, cancel via the conversation's stop message.
- A tool error is not a failed turn: the error text goes into the context as the
  result and the model answers around it (`TestRunToolFailureIsReportedToTheModel`).
- 429/5xx from the provider are retried with exponential backoff, three attempts;
  other 4xx are surfaced immediately as a `failed` event.

## Evidence

- `provider_test.go` — `TestOpenAIProviderAssemblesToolCallDeltas`,
  `TestAnthropicProviderAssemblesToolUse` (recorded SSE fixtures from both APIs, plus
  the retry paths).
- `loop_test.go` — simple reply, one tool call, two sequential calls, tool failure,
  iteration limit, cancellation, non-chat rejection.
- `scripts/perf/mock-llm.py` serves the same shape for e2e: the `[[interstorm-tool:<preset>]]`
  marker makes it emit a streamed `create_document` / `create_spreadsheet` /
  `create_presentation` call, and the follow-up request (which contains a `tool`
  message) gets a plain text reply. `apps/e2e/tests/projects/chat-office-files.spec.ts`
  asserts the resulting file is downloadable, so the loop and the real MCP server are
  covered end to end.
