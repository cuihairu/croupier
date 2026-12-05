// Copyright 2025 Croupier Authors
// Licensed under the Apache License, Version 2.0

using System.Net;

namespace Croupier.Sdk;

/// <summary>
/// AUD-068: a write request that finally failed leaves the outcome unknown -- the request may already have taken effect on the server before the response was lost.
/// Callers must treat the result as "unknown" and, when needed, confirm it via a business idempotency key or a reconciliation endpoint.
/// </summary>
public sealed class ResultUnknownException : HttpRequestException
{
    /// <summary>Creates the write-result-unknown exception, keeping the original error and the HTTP status code (empty when there is no response).</summary>
    public ResultUnknownException(string message, Exception? innerException = null, HttpStatusCode? statusCode = null)
        : base("result unknown after write: " + message, innerException, statusCode)
    {
    }
}
