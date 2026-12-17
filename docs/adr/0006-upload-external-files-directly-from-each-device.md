# Upload external files directly from each device

The device prepares the file, requests an [upload grant](../../GLOSSARY.md) for the chosen destination and sends the file directly to the upload service over HTTPS. This keeps the file contents off the blabbrr server and avoids operating a relay.

The service sees the device’s IP address. A browser can also reveal the chat origin and needs the service to allow cross-origin uploads and readable responses. Each device asks for approval before sending a file. Changing the recipient requires new approval. Revoking a grant cannot recall bytes already sent or a reusable key already released under [ADR 0005](0005-share-encrypted-upload-credentials.md).
