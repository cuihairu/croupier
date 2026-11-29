# Security Configuration

## Rules

- The C++ TCP transport does not implement TLS: only plaintext connects (`insecure=true`, the default). Requesting secure mode (`insecure=false`) throws at connect (`sdks/cpp/src/croupier_client.cpp:595-602`, AUD-014)
- For cross-host or compliance-sensitive scenarios, front the connection with a network-layer channel (mTLS sidecar/tunnel) until SDK-level TLS lands; track `sdks/SDK_FEATURE_MATRIX.md` for status

## Note

- TLS is the session's security configuration, not a new transport kind
