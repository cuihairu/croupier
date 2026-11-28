"""BUG-038 regression: handler exceptions during synchronous invoke must produce an error response frame, not be swallowed.

Before the fix: exceptions raised by `_handle_inbound_invoke` were swallowed by the
transport `_process_inbound` except branch (logged but no frame returned), leaving
callers blocked until their own deadline (a 15s timeout illusion). Aligned with the
Go SDK: invoke errors return an `InvokeResponse{"error":...}` payload frame; the
transport layer backstops with an empty-body frame ("failures must still answer the Agent").
"""

import json
from unittest import mock

import croupier as croupier_pkg
from croupier import CroupierClient, ClientConfig, FunctionDescriptor
from croupier import protocol
from croupier.transport.tcp import TCPTransport


def make_client(handler) -> CroupierClient:
    client = CroupierClient(ClientConfig())
    descriptor = FunctionDescriptor(
        id="inventory.grant",
        version="1.0.0",
        input_schema={
            "type": "object",
            "properties": {
                "playerId": {"type": "string"},
                "templateId": {"type": "string"},
            },
            "required": ["playerId", "templateId"],
        },
    )
    client.register_function(descriptor, handler)
    return client


def invoke_request(function_id: str, payload: dict) -> bytes:
    req = croupier_pkg.invocation_pb2.InvokeRequest(
        function_id=function_id,
        payload=json.dumps(payload).encode("utf-8"),
    )
    return req.SerializeToString()


def parse_invoke_response(body: bytes):
    resp = croupier_pkg.invocation_pb2.InvokeResponse()
    resp.ParseFromString(body)
    return resp


def test_handler_exception_returns_error_payload():
    """When the handler raises, an error payload frame returns immediately instead of being swallowed."""
    client = make_client(lambda metadata, payload: (_ for _ in ()).throw(ValueError("playerId and templateId are required")))
    body = client._handle_inbound_invoke(invoke_request("inventory.grant", {"playerId": "p1"}))
    resp = parse_invoke_response(body)
    error = json.loads(resp.payload.decode("utf-8"))
    assert "playerId and templateId are required" in error["error"]


def test_unregistered_function_returns_error_payload():
    """Unregistered function → error payload frame (before the fix the raise was swallowed → caller timed out)."""
    client = make_client(lambda metadata, payload: b"ok")
    body = client._handle_inbound_invoke(invoke_request("player.ban", {"id": "p1"}))
    resp = parse_invoke_response(body)
    error = json.loads(resp.payload.decode("utf-8"))
    assert "player.ban" in error["error"]


def test_handler_success_path_unchanged():
    """Happy path unaffected: the payload is returned verbatim."""
    client = make_client(lambda metadata, payload: json.dumps({"ok": True}).encode())
    body = client._handle_inbound_invoke(invoke_request("inventory.grant", {"playerId": "p1", "templateId": "sword_01"}))
    resp = parse_invoke_response(body)
    assert json.loads(resp.payload.decode("utf-8")) == {"ok": True}


def test_transport_fallback_always_answers():
    """Transport backstop: handler exceptions that slip through (e.g. deserialization failures) also return an empty-body frame."""
    transport = TCPTransport()
    transport.set_handler(
        lambda msg_id, req_id, body: (_ for _ in ()).throw(RuntimeError("boom"))
    )
    sent = []
    with mock.patch.object(transport, "send_response", side_effect=lambda m, r, b: sent.append((m, r, b))):
        msg_id = protocol.MSG_INVOKE_REQUEST
        transport._process_inbound(msg_id, req_id=42, body=b"\xff")  # invalid protobuf
    assert len(sent) == 1
    resp_msg_id, req_id, resp_body = sent[0]
    assert resp_msg_id == protocol.get_response_msg_id(msg_id)
    assert req_id == 42
    assert resp_body == b""


def test_transport_success_path_sends_handler_body():
    """Control: when the handler returns normally, the transport returns the handler body."""
    transport = TCPTransport()
    transport.set_handler(lambda msg_id, req_id, body: b"handled")
    sent = []
    with mock.patch.object(transport, "send_response", side_effect=lambda m, r, b: sent.append((m, r, b))):
        msg_id = protocol.MSG_INVOKE_REQUEST
        transport._process_inbound(msg_id, req_id=7, body=b"")
    assert sent == [(protocol.get_response_msg_id(msg_id), 7, b"handled")]
