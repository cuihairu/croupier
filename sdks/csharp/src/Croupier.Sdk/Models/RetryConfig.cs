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
/// Automatic retry configuration (aligned with the Go/Java SDKs' RetryConfig).
/// </summary>
public sealed class RetryConfig
{
    /// <summary>Whether retry is enabled. Default true.</summary>
    public bool Enabled { get; set; } = true;

    /// <summary>The maximum number of attempts including the first request. Default 3.</summary>
    public int MaxAttempts { get; set; } = 3;

    /// <summary>The delay before the first retry (milliseconds). Default 100.</summary>
    public int InitialDelayMs { get; set; } = 100;

    /// <summary>The delay ceiling (milliseconds). Default 5000.</summary>
    public int MaxDelayMs { get; set; } = 5000;

    /// <summary>The exponential backoff multiplier. Default 2.0.</summary>
    public double BackoffMultiplier { get; set; } = 2.0;

    /// <summary>The jitter factor [0,1]. Default 0.1.</summary>
    public double JitterFactor { get; set; } = 0.1;

    /// <summary>Extra HTTP status codes that trigger a retry (429 and 5xx are always retryable by default).</summary>
    public IReadOnlyList<int> RetryableStatusCodes { get; set; } = Array.Empty<int>();

    /// <summary>
    /// AUD-068: whether write requests (POST/PUT/DELETE) may be retried automatically. Default false -- a write may already have
    /// taken effect before the response was lost; enable it only when the caller declares the endpoint replayable (e.g. the server consumes an Idempotency-Key).
    /// </summary>
    public bool RetryWrites { get; set; } = false;

    /// <summary>Returns a normalized copy with defaults filled in.</summary>
    public RetryConfig Normalized()
    {
        var clone = (RetryConfig)MemberwiseClone();
        if (clone.MaxAttempts < 1) clone.MaxAttempts = 1;
        if (clone.BackoffMultiplier <= 0) clone.BackoffMultiplier = 2.0;
        if (clone.InitialDelayMs < 0) clone.InitialDelayMs = 0;
        if (clone.MaxDelayMs < 0) clone.MaxDelayMs = 0;
        return clone;
    }

    /// <summary>Decides whether a status code is retryable.</summary>
    public bool IsRetryableStatus(int statusCode) =>
        statusCode == 429 || statusCode >= 500 || RetryableStatusCodes.Contains(statusCode);

    /// <summary>Computes the delay (milliseconds) before the attempt-th retry (0-based).</summary>
    public double DelayMs(int attempt)
    {
        var normalized = Normalized();
        double delay = normalized.InitialDelayMs * Math.Pow(normalized.BackoffMultiplier, attempt);
        if (normalized.MaxDelayMs > 0)
        {
            delay = Math.Min(delay, normalized.MaxDelayMs);
        }
        if (normalized.JitterFactor > 0)
        {
            delay += delay * normalized.JitterFactor * (Random.Shared.NextDouble() * 2 - 1);
        }
        return Math.Max(0, delay);
    }
}
