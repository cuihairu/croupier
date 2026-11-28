"""CR-FIX-05 cross-SDK behavioral contract golden vector tests (Python SDK side).

Reads proto/contracts/golden_vectors.json (language-neutral byte vectors) and asserts
that this SDK's new_message output matches the vector frames byte for byte and that
parse_message restores (version, msg_id, req_id, body). Any wire-semantics drift fails.
"""

import json
from pathlib import Path

from croupier.protocol import (
    VERSION_1,
    MSG_REGISTER_REQUEST,
    MSG_HEARTBEAT_REQUEST,
    MSG_TASK_EVENT,
    new_message,
    parse_message,
)

REPO = Path(__file__).resolve().parents[2]
if not (REPO / "proto").exists():
    # Tests run from the repo root or a subdirectory: backstop by searching upward for proto/.
    for cand in Path(__file__).resolve().parents:
        if (cand / "proto" / "contracts").exists():
            REPO = cand
            break
VECTORS = json.loads((REPO / "proto" / "contracts" / "golden_vectors.json").read_text())


def _h(s: str) -> bytes:
    return bytes.fromhex(s)


def test_golden_vectors_wire_frames():
    for name, vec in VECTORS["vectors"].items():
        body = _h(vec["body"])
        want_frame = _h(vec["frame"])
        msg_id = int(vec["msgId"], 16)
        req_id = int(vec["reqId"], 16)

        got = new_message(msg_id, req_id, body)
        assert got == want_frame, f"{name}: frame mismatch got={got.hex()} want={want_frame.hex()}"

        version, got_msg_id, got_req_id, got_body = parse_message(want_frame)
        assert version == VERSION_1, f"{name}: version {version}"
        assert got_msg_id == msg_id, f"{name}: msgId 0x{got_msg_id:06x} != 0x{msg_id:06x}"
        assert got_req_id == req_id, f"{name}: reqId {got_req_id} != {req_id}"
        assert got_body == body, f"{name}: body mismatch"


def test_golden_vectors_msg_ids_are_known():
    """The msgId used by the vectors must map to a known constant in this SDK (the contract surface must not drift)."""
    v = VECTORS["vectors"]
    assert int(v["register_request"]["msgId"], 16) == MSG_REGISTER_REQUEST
    assert int(v["heartbeat_request"]["msgId"], 16) == MSG_HEARTBEAT_REQUEST
    assert int(v["task_event"]["msgId"], 16) == MSG_TASK_EVENT
