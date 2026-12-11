### strings.Contains on a RAW JSON frame can never match a Windows path or angle bracket — needles need the escaped spelling too
- **Saw**: 2026-11-17/18 Windows nightlies: `TestWeb_CommandE2E` failed `default frame …"text":"候选项目：\n• C:\\Users\\RUNNER~1\\…"} lacks "C:\\Users\\RUNNER~1\\…"` — both print identically. Sibling c_evbzyh: `用法：/bind <项目路径>` never matched (wire: `\u003c项目路径\u003e`).
- **Why**: it scans the raw SSE data line (marshalled JSON, undecoded): `\` doubled, `<`/`>`/`&` as `\u003c`-class escapes: `json.Marshal`/`NewEncoder` HTML-escape by default; every `Send`/`SendStream` envelope rides that.
- **Fix**: `containsFrameText` tries the needle verbatim, then `json.Marshal`-escaped (quotes stripped); `TestContainsFrameText` Marshals a Windows-shaped frame so `/`-path lanes exercise it (c_45npoi).
- **Lesson**: substring asserts on marshalled-JSON wire text need an escape-aware matcher (`containsFrameText`, for every new raw-frame helper) or a decoded frame.
- **Refs**: `internal/controlplane/webfrontend_cmd_test.go`
