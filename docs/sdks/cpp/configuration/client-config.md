# Client Config

This page is the canonical entry point for C++ SDK configuration semantics. Configuration expresses only the current unified session model; it no longer binds to the legacy local-listener, callback, or any specific transport implementation.

## Recommended Configuration Model

```json
{
  "agent_addr": "127.0.0.1:19091",
  "timeout_seconds": 30,
  "heartbeat_interval": 30,
  "insecure": true,
  "auto_reconnect": true,
  "reconnect_interval_seconds": 1,
  "reconnect_max_attempts": 30
}
```

## Field Reference

Keys recognized by `ClientConfigLoader` (`sdks/cpp/src/config/client_config_loader.cpp:79-159`):

| Field                        | Description                                              |
| ---------------------------- | -------------------------------------------------------- |
| `game_id` / `env`            | Scope identifiers                                        |
| `service_id` / `service_version` | Service identity                                    |
| `agent_addr`                 | Address of the Agent's local gateway                     |
| `control_addr`               | Control-plane address (optional)                         |
| `provider_lang` / `provider_sdk` | Provider self-declared language/SDK                  |
| `timeout_seconds`            | Per-request timeout                                      |
| `heartbeat_interval`         | Provider heartbeat interval (seconds)                    |
| `insecure`                   | Plaintext mode; `false` throws (TLS unimplemented)       |
| `auto_reconnect`             | Automatic reconnection                                   |
| `reconnect_interval_seconds` | Reconnect retry interval                                 |
| `reconnect_max_attempts`     | Reconnect attempt cap                                    |
| `auth.token` (or `auth_token`) | Auth token                                             |
| `auth.headers` / `headers`   | Extra auth headers                                       |
| `security.cert_file` / `key_file` / `ca_file` / `server_name` (flat forms accepted) | TLS material fields (accepted for forward compatibility; transport does not use TLS yet) |

## Configuration Principles

- Keep the field set minimal; only keep capabilities that are explicitly needed today.
- `SDK <-> Agent` connects to the Agent's local gateway by default.
- TLS is not implemented in the C++ transport (AUD-014): only plaintext connects; `insecure=false` throws at connect (`sdks/cpp/src/croupier_client.cpp:595-602`).
- Reconnection should be on by default so a brief Agent restart does not leave the business process unavailable for long.

## Profile Overlays

`ClientConfigLoader::LoadProfile(dir, profile)` loads `base.json` first and then overlays `profile + ".json"`. Only fields **explicitly present** in the profile file override the base configuration; omitted fields keep the base value (or `CreateDefaultConfig()` when no base file exists). This applies to booleans and numeric zero values too:

- `{"env": "staging"}` changes only `env`. It does not reset `insecure`, `auto_reconnect`, timeouts, retry counts, or security paths from the base file.
- `"insecure": false`, `"auto_reconnect": false`, and `"reconnect_max_attempts": 0` are explicit values and do override the base.
- Security fields are accepted as flat (`ca_file`) or nested (`security.ca_file`) keys, with the nested form winning when both are present. `auth.token`, `auth.headers`, and `headers` likewise overlay the base values.
- An invalid profile JSON file throws a `std::runtime_error` with the profile path.

`LoadFromFile` and `LoadFromJson` still apply parser defaults for standalone config files; presence-aware merging is specific to `LoadProfile`.

## Known Boundary (AUD-014)

The C++ TCP transport does **not** implement TLS yet. When a secure session is requested (`insecure=false`, which registers the provider with `transport_security_mode=tls`), the SDK **explicitly rejects the connection** instead of silently downgrading to plaintext — `Connect()` returns `false` and `LastError()` carries the reason ("does not implement TLS"). This prevents the false claim of a TLS session over a plaintext socket.

- Use `insecure=true` (the default) for plaintext `SDK <-> Agent` connections.
- Full TLS (OpenSSL handshake, CA/cert/key verification) is a follow-up; the feature matrix is marked accordingly.

## Prohibited Fields

The following fields belong to the legacy callback or local-listener models and must not appear in new configurations:

- `rpc_addr`
- `local_listen`
- `grpc_target`
- `grpc_addr`
- `nng_server`
- `callback_addr`
