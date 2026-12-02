// Copyright 2025 Croupier Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

namespace Croupier.Sdk.Models;

/// <summary>
/// Function invocation options
/// </summary>
public class InvokeOptions
{
    /// <summary>
    /// Game ID
    /// </summary>
    public string? GameId { get; set; }

    /// <summary>
    /// Environment
    /// </summary>
    public string? Env { get; set; }

    /// <summary>
    /// Timeout (seconds)
    /// </summary>
    public int TimeoutSeconds { get; set; } = 30;

    /// <summary>
    /// Idempotency key (used to prevent duplicate execution)
    /// </summary>
    public string? IdempotencyKey { get; set; }

    /// <summary>
    /// Request ID (used for tracing)
    /// </summary>
    public string? RequestId { get; set; }

    /// <summary>
    /// User ID (used for auditing)
    /// </summary>
    public string? UserId { get; set; }

    /// <summary>
    /// Custom metadata
    /// </summary>
    public Dictionary<string, string>? Metadata { get; set; }

    /// <summary>
    /// Retry configuration for this invocation (overrides InvokerConfig.Retry).
    /// </summary>
    public RetryConfig? Retry { get; set; }
}

/// <summary>
/// Function invocation context
/// </summary>
public class FunctionContext
{
    /// <summary>
    /// Function ID
    /// </summary>
    public required string FunctionId { get; init; }

    /// <summary>
    /// Call ID
    /// </summary>
    public required string CallId { get; init; }

    /// <summary>
    /// Game ID
    /// </summary>
    public required string GameId { get; init; }

    /// <summary>
    /// Environment
    /// </summary>
    public required string Env { get; init; }

    /// <summary>
    /// User ID
    /// </summary>
    public string? UserId { get; init; }

    /// <summary>
    /// Request timestamp
    /// </summary>
    public long Timestamp { get; init; }

    /// <summary>
    /// Idempotency key
    /// </summary>
    public string? IdempotencyKey { get; init; }

    /// <summary>
    /// Caller service ID
    /// </summary>
    public string? CallerServiceId { get; init; }
}

/// <summary>
/// Function invocation result
/// </summary>
public class InvokeResult
{
    /// <summary>
    /// Whether successful
    /// </summary>
    public required bool Success { get; init; }

    /// <summary>
    /// Response data
    /// </summary>
    public string? Data { get; init; }

    /// <summary>
    /// Error information
    /// </summary>
    public string? Error { get; init; }

    /// <summary>
    /// Error code
    /// </summary>
    public string? ErrorCode { get; init; }

    /// <summary>
    /// AUD-069: Server accepted the request for approval instead of executing it.
    /// The caller must preserve this ID to follow the approval workflow.
    /// </summary>
    public string? ApprovalId { get; init; }

    /// <summary>
    /// Approval workflow key returned by the Server (for example single_admin).
    /// </summary>
    public string? ApprovalWorkflow { get; init; }

    /// <summary>
    /// Server status of the pending response (for example approval_required).
    /// </summary>
    public string? ApprovalStatus { get; init; }

    /// <summary>
    /// True when this response is a pending approval, not a business result.
    /// </summary>
    public bool ApprovalRequired => ApprovalId is not null;

    /// <summary>
    /// Duration of the call (milliseconds)
    /// </summary>
    public long DurationMs { get; init; }

    /// <summary>
    /// Create a success result
    /// </summary>
    public static InvokeResult Succeeded(string data, long durationMs = 0) =>
        new() { Success = true, Data = data, DurationMs = durationMs };

    /// <summary>
    /// Create a failure result
    /// </summary>
    public static InvokeResult Failed(string error, string? errorCode = null, long durationMs = 0) =>
        new() { Success = false, Error = error, ErrorCode = errorCode, DurationMs = durationMs };

    /// <summary>
    /// AUD-069: create a pending-approval result carrying the Server approval credential.
    /// </summary>
    public static InvokeResult Pending(string approvalId, string? approvalWorkflow, string? status, string? traceId, long durationMs = 0) =>
        new()
        {
            Success = false,
            ApprovalId = approvalId,
            ApprovalWorkflow = approvalWorkflow,
            ApprovalStatus = status,
            Error = traceId is null
                ? $"request submitted for approval (approvalId={approvalId})"
                : $"request submitted for approval (approvalId={approvalId}, traceId={traceId})",
            ErrorCode = "APPROVAL_REQUIRED",
            DurationMs = durationMs,
        };
}
