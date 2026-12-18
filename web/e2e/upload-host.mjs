import { execFileSync } from "node:child_process"
import { readFileSync, writeFileSync } from "node:fs"
import { join } from "node:path"

const dir = process.env.BLABBRR__DEMO_DIR
export const file = name => join(dir, name)
const openssl = (...args) => execFileSync("openssl", args, { cwd: dir, stdio: "pipe" })
writeFileSync(file("tls.cnf"), `[req]
distinguished_name=names
[names]
[authority]
basicConstraints=critical,CA:TRUE
keyUsage=critical,keyCertSign,cRLSign
[host]
basicConstraints=critical,CA:FALSE
subjectAltName=IP:127.0.0.1,DNS:upload.gofile.io
extendedKeyUsage=serverAuth
`)
const request = ["req", "-config", "tls.cnf", "-new", "-nodes", "-newkey", "rsa:2048"]
openssl(...request, "-x509", "-extensions", "authority", "-days", "1", "-subj", "/CN=Fixture", "-keyout", "ca.key", "-out", "ca.pem")
openssl(...request, "-subj", "/CN=127.0.0.1", "-keyout", "host.key", "-out", "host.csr")
openssl("x509", "-req", "-in", "host.csr", "-CA", "ca.pem", "-CAkey", "ca.key", "-CAcreateserial", "-out", "host.pem", "-days", "1", "-extfile", "tls.cnf", "-extensions", "host")

export const tls = { key: readFileSync(file("host.key")), cert: readFileSync(file("host.pem")) }
