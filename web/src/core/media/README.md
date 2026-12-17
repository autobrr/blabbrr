# Preparing an attachment

The session reads the header, then calls `imageJob` with the mode for this batch. The picker uses `choose` to probe each candidate before offering modes. Paste and drop use the one-shot override or the preferred cleaned mode. The session snapshots the optimized settings when the batch starts. A null job leaves the file subject to the original media warning.

Both adapters run `inspect` off the UI thread. It bounds the source and returns the primary image extent, raw dimensions and scaled dimensions before orientation. A probe returns the source unchanged. For a conversion, the adapter applies orientation once and returns a fresh file handle and byte count. Register a stop callback and reject unsafe inputs and rendering failures. Return `transparent` when JPEG would discard alpha and `unavailable` for an encoder failure. The queue prepares an alternative locally and requires confirmation before sending it. Keep the original available for explicit confirmation.

The queue owns naming, approval, final size checks and disposal. Each new destination receives the same prepared attachment. A cleaned handle may have a separate release callback.
