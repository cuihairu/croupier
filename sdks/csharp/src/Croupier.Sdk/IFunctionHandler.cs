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

using Croupier.Sdk.Models;

namespace Croupier.Sdk;

/// <summary>
/// The function-handler delegate
/// </summary>
/// <param name="context">The function-invocation context</param>
/// <param name="payload">The request payload (a JSON string)</param>
/// <returns>The response payload (a JSON string)</returns>
public delegate Task<string> FunctionHandlerDelegate(
    FunctionContext context,
    string payload);

/// <summary>
/// The synchronous function-handler delegate
/// </summary>
/// <param name="context">The function-invocation context</param>
/// <param name="payload">The request payload (a JSON string)</param>
/// <returns>The response payload (a JSON string)</returns>
public delegate string SyncFunctionHandlerDelegate(
    FunctionContext context,
    string payload);

/// <summary>
/// The function-handler interface
/// </summary>
public interface IFunctionHandler
{
    /// <summary>
    /// Handles a function invocation
    /// </summary>
    /// <param name="context">The function-invocation context</param>
    /// <param name="payload">The request payload (a JSON string)</param>
    /// <returns>The response payload (a JSON string)</returns>
    Task<string> HandleAsync(FunctionContext context, string payload);
}

/// <summary>
/// The function-handler base class
/// </summary>
public abstract class FunctionHandlerBase : IFunctionHandler
{
    /// <summary>
    /// Handles a function invocation asynchronously
    /// </summary>
    public abstract Task<string> HandleAsync(FunctionContext context, string payload);

    /// <summary>
    /// Handles a function invocation synchronously (the default implementation)
    /// </summary>
    public virtual string Handle(FunctionContext context, string payload)
    {
        // call the async method synchronously and await it by default
        return HandleAsync(context, payload).GetAwaiter().GetResult();
    }
}

/// <summary>
/// The delegate function-handler adapter
/// </summary>
public class DelegateFunctionHandler : IFunctionHandler
{
    private readonly FunctionHandlerDelegate _handler;

    public DelegateFunctionHandler(FunctionHandlerDelegate handler)
    {
        _handler = handler ?? throw new ArgumentNullException(nameof(handler));
    }

    public Task<string> HandleAsync(FunctionContext context, string payload)
    {
        return _handler(context, payload);
    }
}

/// <summary>
/// The synchronous delegate function-handler adapter
/// </summary>
public class SyncDelegateFunctionHandler : IFunctionHandler
{
    private readonly SyncFunctionHandlerDelegate _handler;

    public SyncDelegateFunctionHandler(SyncFunctionHandlerDelegate handler)
    {
        _handler = handler ?? throw new ArgumentNullException(nameof(handler));
    }

    public Task<string> HandleAsync(FunctionContext context, string payload)
    {
        try
        {
            var result = _handler(context, payload);
            return Task.FromResult(result);
        }
        catch (Exception ex)
        {
            return Task.FromException<string>(ex);
        }
    }
}
