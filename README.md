# ssrf-webhook-demo

A tiny webhook sender that is vulnerable to SSRF, and the same sender with a dial-time guard.

Companion code for the article **SSRF in a Webhook Sender: Check the Address You Dial, Not the URL**.

> **Warning**
> `sender-vulnerable` is intentionally vulnerable. Run it on your own machine only and never deploy it. All three programs listen on `127.0.0.1`, so nothing else on your network can reach them.

## What is in here

| Path | Port | What it is |
| --- | --- | --- |
| `cmd/internal` | 8080 | The "internal service". It answers `Hello from internal service`. |
| `cmd/sender-vulnerable` | 9090 | A webhook panel that saves URLs and sends a GET to them. Checks the URL only. |
| `cmd/sender-guarded` | 9090 | The same panel, with the guard from the article. |

Both senders use port 9090, so run one at a time. Go 1.22 or newer is required.

## 1. See the bug

Terminal 1:

```
go run ./cmd/internal
```

Terminal 2:

```
go run ./cmd/sender-vulnerable
```

Open http://127.0.0.1:9090/panel, save `http://localhost:8080` and press **Send request**. The panel shows:

```
Target response: HTTP 200
Hello from internal service
```

The same thing with curl:

```
curl -X POST localhost:9090/webhooks -d '{"url":"http://localhost:8080"}'
curl -X POST localhost:9090/send -d '{"id":1}'
```

### More things to try

- **The sender can call itself.** Store a webhook, then save and send `http://localhost:9090/events`. The response contains every webhook the sender has received.

  ```
  curl -X POST localhost:9090/webhook -d '{"secret":"x"}'
  ```

- **The error is a scanner.** Save `http://localhost:1` and `http://nonexistent.invalid` and send both. One fails with `connection refused`, the other with `no such host`. A user can use the difference to map the network.
- **Odd spellings.** Try `http://127.1:8080`, `http://2130706433:8080` and `http://0x7f.0.0.1:8080`. The save step accepts all of them. Whether they reach loopback depends on the resolver: in the article's test on macOS they did, on Linux with Go's built-in resolver they fail with `no such host`.

## 2. See the fix

Stop the vulnerable sender, then run:

```
go run ./cmd/sender-guarded
```

Repeat the steps above. The URLs still save, but sending now fails:

```
delivery failed
```

The reason (`address blocked: 127.0.0.1:8080`) goes to the server log only, never to the browser.

Now allow loopback, the way a deployment would allow its cluster's Service CIDR:

```
WEBHOOK_ALLOW=127.0.0.0/8,::1/128 go run ./cmd/sender-guarded
```

The same button answers `Hello from internal service` again. `WEBHOOK_ALLOW` is a comma separated list of CIDRs. It is read from the environment and there is deliberately no way to change it from the panel.

## 3. See the difference

```
diff -u cmd/sender-vulnerable/main.go cmd/sender-guarded/main.go
```

There are two changes:

1. The HTTP client comes from `NewWebhookClient` instead of `&http.Client{...}`.
2. A failed delivery returns `delivery failed` and logs the detail, instead of returning `err.Error()`.

The guard itself lives in `cmd/sender-guarded/guard.go`.

## How the guard works

- `net.Dialer.Control` runs after the name is resolved and before the connection is made, with the address about to be dialled. Whatever the URL looked like, this is the real destination.
- The transport uses no proxy, because through a proxy the dialled address is the proxy's.
- Redirects are not followed. A `3xx` is the result of the delivery.
- `internal()` covers loopback, private, link-local, multicast, unspecified, shared (`100.64.0.0/10`), other reserved ranges and NAT64, after unmapping IPv4-mapped IPv6 addresses.
- `mayReach()` lets an internal address through only if it is inside a network from the allowlist.

## Tests

```
go test ./...
```

They cover the address classification (metadata endpoint, shared space, NAT64, IPv4-mapped, unique local), the default block, the allowlist, redirects that are not followed, and odd spellings of loopback.

## Limits

This is a demo, not production code.

- Everything is in memory, with no authentication, rate limit or request size limit.
- The panel returns the response body to the browser so the bug is visible. A real sender usually does not, which makes the bug blind but not harmless.
- The save step does not check the address on purpose. A check at save time is a courtesy to the user. The defence is the check at dial time.
- The reserved list is not exhaustive. 6to4 (`2002::/16`) and Teredo (`2001::/32`) also embed IPv4 addresses.
- The guard is one layer. Restrict egress at the network level as well, for example with an egress NetworkPolicy.
