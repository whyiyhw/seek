<!-- pitfalls-absorbed: original-section: deepseek-api -->
### [已吸收] FIM endpoint is at `/beta/completions` with legacy OpenAI shape
- **Saw**: when wiring the FIM client I tried to send it to `/chat/completions` with a `prompt` field — got 400 back
- **Why**: DeepSeek's fill-in-the-middle lives at `/beta/completions` (note the path) and uses the **legacy OpenAI text-completion schema**: `{prompt, suffix, ...}` → `{choices[0].text, ...}` — not the chat/messages shape
- **Fix**: `pkg/deepseek/fim.go` uses dedicated `FIMRequest` / `FIMResponse` types and the right endpoint. Commit `2af3b62`
- **Lesson**: don't assume an OpenAI-compatible provider's auxiliary endpoints follow the chat shape. Read the docs end to end before extending the client
- **Refs**: `pkg/deepseek/fim.go`, `pkg/deepseek/client.go:endpointFIM`
- **已吸收**: FIM 工具链整链退役（`0c801629`「退役 fim_complete 工具链」/ c_qjaksw）——`pkg/deepseek` 的 FIM client 即其唯一消费者，一并删除；标题主语已不存在，留存只为「辅助端点未必跟随 chat 形状」这一判断
