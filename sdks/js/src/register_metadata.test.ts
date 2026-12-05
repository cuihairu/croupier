/**
 * Register metadata passthrough regression (root cause of the 2026-09-11 production tags loss):
 *
 * The function field mapping in serializeProviderConnectProtobufRequest previously missed
 * tags / operationId / deprecated: present in getRegisterRequest and in the proto contract
 * (tags=3 / operation_id=6 / deprecated=7), yet dropped at serialization time. In production,
 * when the JS demo and the go/cpp demos shared one function registration space, a JS re-register
 * wiped function_contracts tags to null (agent funcMeta is last-registrant-wins).
 */

import * as protobuf from "protobufjs";
import { BasicClient } from "./index";

const ROUND_TRIP_PROTO = `
syntax = "proto3";
package croupier.sdk.v1;

message ProviderFunctionDescriptor {
  string id = 1;
  string version = 2;
  repeated string tags = 3;
  string summary = 4;
  string operation_id = 6;
  bool deprecated = 7;
  string resource = 10;
  string operation = 11;
}

message ProviderConnectRequest {
  string service_id = 1;
  string version = 2;
  repeated ProviderFunctionDescriptor functions = 3;
}
`;

const root = protobuf.parse(ROUND_TRIP_PROTO).root;
const ConnectRequest = root.lookupType(
  "croupier.sdk.v1.ProviderConnectRequest",
);

interface DecodedFunction {
  id: string;
  tags: string[];
  summary: string;
  operationId: string;
  deprecated: boolean;
}

describe("register metadata protobuf round-trip", () => {
  it("carries tags, operationId and deprecated through the register frame", () => {
    const client = new BasicClient({ insecure: true });
    client.registerFunction(
      {
        id: "player.get",
        version: "1.0.0",
        tags: ["player", "get"],
        summary: "player get",
        description: "demo",
        operationId: "player.get",
        resource: "player",
        operation: "get",
        capability: "item_query",
        risk: "safe",
      },
      async () => "ok",
    );

    const serializer = client as unknown as {
      serializeProviderConnectProtobufRequest: (req: unknown) => Buffer;
    };
    const buf = serializer.serializeProviderConnectProtobufRequest(
      client.getRegisterRequest(),
    );
    expect(buf.length).toBeGreaterThan(0);

    const decoded = ConnectRequest.toObject(ConnectRequest.decode(buf), {
      defaults: true,
    }) as { functions: DecodedFunction[] };
    expect(decoded.functions).toHaveLength(1);
    const fn = decoded.functions[0];
    expect(fn.tags).toEqual(["player", "get"]);
    expect(fn.summary).toBe("player get");
    expect(fn.operationId).toBe("player.get");
    expect(fn.deprecated).toBe(false);
  });
});
