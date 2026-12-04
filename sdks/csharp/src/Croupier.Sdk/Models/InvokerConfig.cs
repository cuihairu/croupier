// Copyright 2025 Croupier Authors
// Licensed under the Apache License, Version 2.0

namespace Croupier.Sdk.Models;

/// <summary>
/// The L3 invoker configuration. It is independent of the Provider's <see cref="ClientConfig"/> and points at the Server HTTP API.
/// </summary>
public sealed class InvokerConfig
{
    /// <summary>
    /// The Server REST API base URL, e.g. <c>https://server.example/api/v1</c>.
    /// </summary>
    public string ServerBaseUrl { get; set; } = "http://127.0.0.1:18780/api/v1";

    /// <summary>
    /// The optional bearer token.
    /// </summary>
    public string? AuthToken { get; set; }

    /// <summary>
    /// The default game scope.
    /// </summary>
    public string? GameId { get; set; }

    /// <summary>
    /// The default environment scope.
    /// </summary>
    public string? Env { get; set; }

    /// <summary>
    /// The per-request HTTP timeout (seconds).
    /// </summary>
    public int TimeoutSeconds { get; set; } = 30;

    /// <summary>
    /// The task-event polling interval (milliseconds).
    /// </summary>
    public int TaskPollIntervalMilliseconds { get; set; } = 500;

    /// <summary>
    /// HTTP headers attached to every invoker request.
    /// </summary>
    public Dictionary<string, string> Headers { get; set; } = new(StringComparer.OrdinalIgnoreCase);

    /// <summary>
    /// The automatic retry configuration for retryable failures (aligned with the Go/Java SDKs).
    /// </summary>
    public RetryConfig? Retry { get; set; }
}

/// <summary>
/// A task event returned by the Server.
/// </summary>
public sealed class TaskEvent
{
    /// <summary>The event sequence number.</summary>
    public long Seq { get; init; }

    /// <summary>The event type.</summary>
    public required string Type { get; init; }

    /// <summary>The progress.</summary>
    public int Progress { get; init; }

    /// <summary>The event message.</summary>
    public string? Message { get; init; }

    /// <summary>The JSON text of the event payload.</summary>
    public string? Payload { get; init; }

    /// <summary>The creation time.</summary>
    public DateTimeOffset? CreatedAt { get; init; }
}
