### An image inside a tool message returns 200 and the model never sees it
- **Saw**: `image_url` in a `role:tool` array content → 200 on DeepSeek direct and OpenDesign, but the model answered "no image"; the same image in a following user message → correct answer.
- **Why**: images are user-message-only; tool parts are dropped silently, no 400.
- **Fix**: read-vision appends images in one user message after the batch (c_ki7gdn, `pkg/agent/toolimage.go`).
- **Lesson**: a 200 proves nothing for multimodal parts; probe with an answer that depends on the image.
- **Refs**: `docs/prd/feature-read-vision.md` §9 P4
