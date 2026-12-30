# Media Vault

A fast, local-first AI media asset & prompt manager.

## Design Principles

- **Read-Only on Source Folders**: Never moves, renames, or mutates your original media directories.
- **100% Local & Offline**: Zero cloud uploads; indexes, thumbnails, and metadata stay strictly on your machine.
- **Automated Metadata Extraction**: Parses embedded ComfyUI/SD PNG `tEXt`/`iTXt` chunks (prompt, workflow JSON, seed, model, sampler) and video properties via local `ffprobe`/`ffmpeg`.
- **Exact + Perceptual Deduplication**: Combines SHA256 exact matching with perceptual hashing (pHash/dHash) to spot near-duplicate images and video keyframes.
- **Instant Search & Waterfall UI**: Full-text search across prompts, workflows, filenames, and tags with a local browser gallery for one-click prompt/workflow copying.

## License

[MIT](LICENSE)
