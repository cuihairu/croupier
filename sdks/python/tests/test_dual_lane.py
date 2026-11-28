"""Two-lane dispatch (control priority): heartbeats remain reachable during business traffic spikes.

Regression background: when business and control traffic shared a queue, a burst of
business handlers filled the queue → heartbeats were fail-fast rejected → the Agent
declared the session dead → overload escalated into a connection avalanche. With two
lanes, control messages (heartbeat/register/drain) use a separate lane and are never rejected.
"""

import threading
import time

import pytest

from croupier import protocol
from croupier.transport.tcp import TCPTransport

from fake_agent import FakeAgent


def test_is_control_request_classification():
    for msg_id in (
        protocol.MSG_PROVIDER_HEARTBEAT_REQUEST,
        protocol.MSG_PROVIDER_CONNECT_REQUEST,
        protocol.MSG_PROVIDER_DRAIN_REQUEST,
        protocol.MSG_HEARTBEAT_REQUEST,
        protocol.MSG_REGISTER_REQUEST,
        protocol.MSG_REGISTER_CAPABILITIES_REQ,
    ):
        assert protocol.is_control_request(msg_id), hex(msg_id)
    for msg_id in (
        protocol.MSG_INVOKE_REQUEST,
        protocol.MSG_START_TASK_REQUEST,
        protocol.MSG_CANCEL_TASK_REQUEST,
        protocol.MSG_STREAM_TASK_REQUEST,
        protocol.MSG_INVOKE_RESPONSE,
    ):
        assert not protocol.is_control_request(msg_id), hex(msg_id)


def test_control_lane_survives_business_saturation():
    """Even after slow handlers fill the business queue, heartbeats must be answered within the deadline."""
    agent = FakeAgent()
    try:
        t = TCPTransport(agent.addr(), inbound_workers=1)
        slow_entered = threading.Event()

        def handler(msg_id: int, req_id: int, body: bytes) -> bytes:
            if msg_id == protocol.MSG_PROVIDER_HEARTBEAT_REQUEST:
                return b"pong"
            # Business message: occupies the sole business worker (the queue fills up soon after)
            slow_entered.set()
            time.sleep(3.0)
            return b""

        t.set_handler(handler)
        t.connect()
        try:
            # Fill the business lane: 1 worker + queue limit 4 → send 6 business requests in a row
            for req_id in range(101, 107):
                agent.push(protocol.MSG_INVOKE_REQUEST, req_id, b"")
            assert slow_entered.wait(2.0), "business handler should have started"

            # Heartbeat amid the spike: with two lanes it should be handled immediately by the control lane
            start = time.monotonic()
            agent.push(protocol.MSG_PROVIDER_HEARTBEAT_REQUEST, 900, b"")
            resp = agent.wait_response(900, timeout=2.0)
            elapsed = time.monotonic() - start
            assert resp is not None, "heartbeat response must arrive during business saturation"
            assert resp[0] == protocol.MSG_PROVIDER_HEARTBEAT_RESPONSE
            assert resp[1] == b"pong"
            assert elapsed < 2.0, f"control lane too slow under load: {elapsed:.2f}s"

            # Control: business queue full → a new business request gets a fail-fast empty response
            agent.push(protocol.MSG_INVOKE_REQUEST, 901, b"")
            resp2 = agent.wait_response(901, timeout=2.0)
            assert resp2 is not None, "saturated business lane must fast-fail with a frame"
            assert resp2[1] == b""
        finally:
            t.close()
    finally:
        agent.stop()
