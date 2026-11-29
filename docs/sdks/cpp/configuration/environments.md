# Environments

Use explicit profiles to distinguish runtime environments:

- `local-dev`
- `intra-cluster`
- `cross-zone-tls`
- `cross-zone-mtls`

## Recommendations

- Plaintext is the only mode today: the C++ transport does not implement TLS (AUD-014, `sdks/cpp/src/croupier_client.cpp:595-602`)
- For cross-host and compliance-sensitive environments, use a network-layer mTLS channel in front of the connection until SDK-level TLS lands
