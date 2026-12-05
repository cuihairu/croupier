/**
 * Instance metadata (ProviderConnectRequest.metadata) serialization regression:
 *
 * BasicClient gains an instanceMetadata option (user-defined multi KV, e.g. serverId). It must ride
 * along with the frame at serialization time (field 13, map<string,string>). Older SDKs that omit the
 * field stay compatible; the agent strips reserved keys (sdkLanguage etc.) and warns on them.
 */

import * as protobuf from "protobufjs";
import { BasicClient } from "./index";

const ROUND_TRIP_PROTO = `
syntax = "proto3";
package croupier.sdk.v1;

message ProviderConnectRequest {
  string service_id = 1;
  string version = 2;
  string sdk_language = 4;
  string sdk_version = 5;
  string sdk_name = 6;
  string game_id = 11;
  string env = 12;
  map<string, string> metadata = 13;
}
`;

const root = protobuf.parse(ROUND_TRIP_PROTO).root;
const ConnectRequest = root.lookupType(
  "croupier.sdk.v1.ProviderConnectRequest",
);

interface DecodedRequest {
  serviceId: string;
  metadata: Record<string, string>;
}

describe("provider instance metadata protobuf round-trip", () => {
  it("carries user metadata key-values through the register frame", () => {
    const client = new BasicClient({
      insecure: true,
      serviceId: "game-demo",
      instanceMetadata: { serverId: "s1", pod: "game-7c4d" },
    });

    const serializer = client as unknown as {
      serializeProviderConnectProtobufRequest: (req: unknown) => Buffer;
    };
    const buf = serializer.serializeProviderConnectProtobufRequest(
      client.getRegisterRequest(),
    );
    expect(buf.length).toBeGreaterThan(0);

    const decoded = ConnectRequest.toObject(ConnectRequest.decode(buf), {
      defaults: true,
    }) as DecodedRequest;
    expect(decoded.serviceId).toBe("game-demo");
    expect(decoded.metadata).toEqual({ serverId: "s1", pod: "game-7c4d" });
  });

  it("carries authToken in metadata when configured (CR-FIX-11)", () => {
    // Handshake auth: authToken is a platform-reserved key; the agent validates it and drops it, it never enters the session
    // metadata; the token is trimmed before injection and coexists with user instanceMetadata.
    const client = new BasicClient({
      insecure: true,
      serviceId: "game-demo",
      authToken: " secret ",
      instanceMetadata: { serverId: "s1" },
    });

    const serializer = client as unknown as {
      serializeProviderConnectProtobufRequest: (req: unknown) => Buffer;
    };
    const buf = serializer.serializeProviderConnectProtobufRequest(
      client.getRegisterRequest(),
    );

    const decoded = ConnectRequest.toObject(ConnectRequest.decode(buf), {
      defaults: true,
    }) as DecodedRequest;
    expect(decoded.metadata).toEqual({ serverId: "s1", authToken: "secret" });
  });

  it("omits authToken key when not configured", () => {
    const client = new BasicClient({
      insecure: true,
      serviceId: "game-demo",
      instanceMetadata: { serverId: "s1" },
    });

    const serializer = client as unknown as {
      serializeProviderConnectProtobufRequest: (req: unknown) => Buffer;
    };
    const buf = serializer.serializeProviderConnectProtobufRequest(
      client.getRegisterRequest(),
    );

    const decoded = ConnectRequest.toObject(ConnectRequest.decode(buf), {
      defaults: true,
    }) as DecodedRequest;
    expect(decoded.metadata).toEqual({ serverId: "s1" });
  });

  it("omits metadata when instanceMetadata is not configured", () => {
    const client = new BasicClient({ insecure: true });

    const serializer = client as unknown as {
      serializeProviderConnectProtobufRequest: (req: unknown) => Buffer;
    };
    const buf = serializer.serializeProviderConnectProtobufRequest(
      client.getRegisterRequest(),
    );

    const decoded = ConnectRequest.toObject(ConnectRequest.decode(buf), {
      defaults: true,
    }) as DecodedRequest;
    expect(decoded.metadata).toEqual({});
  });
});
