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

using System.Reflection;
using Croupier.Sdk.Models;
using Croupier.Sdk.Tests.MockAgent;
using Croupier.Sdk.Transport;
using Croupier.Sdk.V1;
using FluentAssertions;
using Google.Protobuf;
using Xunit;

namespace Croupier.Sdk.Tests;

/// <summary>
/// Coverage boost tests (round 7):
/// - DrainAndRecoverAsync's 30s deadline branch that warns when in-flight calls remain;
/// - OpenAPIImporter.RegisterFromOpenAPI: when RegisterFunction throws, the
///   ContinueOnError skip and default throw (wrapped as InvalidOperationException) branches.
/// </summary>
public sealed class CoverageBoost7ClientTests : IDisposable
{
    private readonly MockAgentServer _agent = new();

    public CoverageBoost7ClientTests()
    {
        _agent.Start();
    }

    public void Dispose() => _agent.DisposeAsync().AsTask().GetAwaiter().GetResult();

    private static readonly MethodInfo InboundMethod = typeof(CroupierClient).GetMethod(
        "HandleInboundRequestAsync", BindingFlags.NonPublic | BindingFlags.Instance)!;

    private static async Task<byte[]> DispatchInboundAsync(CroupierClient client, int msgId, byte[] body)
    {
        var task = (Task<byte[]>)InboundMethod.Invoke(client, new object[] { msgId, 1, body })!;
        return await task;
    }

    private ClientConfig NewConfig(Action<ClientConfig>? customize = null)
    {
        var config = new ClientConfig
        {
            AgentAddr = _agent.Address,
            ServiceId = "boost7-service",
            GameId = "cfg-game",
            Env = "cfg-env",
            AutoReconnect = false,
            HeartbeatIntervalSeconds = 30,
            TimeoutSeconds = 5,
            ConnectTimeoutSeconds = 5,
        };
        customize?.Invoke(config);
        return config;
    }

    private static byte[] InvokeBody(string functionId, string payload) =>
        Google.Protobuf.MessageExtensions.ToByteArray(new InvokeRequest
        {
            FunctionId = functionId,
            Payload = ByteString.CopyFromUtf8(payload),
        });

    private static byte[] DrainBody(string sessionId) =>
        Google.Protobuf.MessageExtensions.ToByteArray(new ProviderDrainRequest
        {
            SessionId = sessionId,
            Reason = "deploy",
            RetryAfterMs = 100,
        });

    [Fact]
    public async Task Drain_InFlightCallExceedsDeadline_CompletesWithTimeoutWarning()
    {
        // In-flight calls never released: the drain wait loop exits after the 30s deadline,
        // logs the "Drain timeout ... still running" warning and finishes the drain (no reconnect).
        using var client = new CroupierClient(NewConfig());
        var handlerEntered = new TaskCompletionSource(TaskCreationOptions.RunContinuationsAsynchronously);
        var handlerRelease = new TaskCompletionSource(TaskCreationOptions.RunContinuationsAsynchronously);
        client.RegisterFunction(new FunctionDescriptor { Id = "fn.stuck", Version = "1.0.0" },
            async (ctx, payload) =>
            {
                handlerEntered.TrySetResult();
                await handlerRelease.Task;
                return "stuck-done";
            });

        var invokeTask = Task.Run(() => DispatchInboundAsync(client, Protocol.MsgInvokeRequest,
            InvokeBody("fn.stuck", "{}")));
        await handlerEntered.Task.WaitAsync(TimeSpan.FromSeconds(5));
        client.ActiveInboundCalls.Should().Be(1);

        await DispatchInboundAsync(client, Protocol.MsgProviderDrainRequest, DrainBody("session-timeout"));
        client.IsDraining.Should().BeTrue();

        // The deadline is hardcoded at 30s: after it elapses the drain should still wrap up cleanly.
        var deadline = DateTime.UtcNow.AddSeconds(40);
        while (client.IsDraining && DateTime.UtcNow < deadline)
        {
            await Task.Delay(200);
        }
        client.IsDraining.Should().BeFalse("deadline exceeded ends the drain loop despite in-flight call");
        client.IsConnected.Should().BeFalse();

        handlerRelease.TrySetResult();
        var invokeResponse = await invokeTask.WaitAsync(TimeSpan.FromSeconds(5));
        InvokeResponse.Parser.ParseFrom(invokeResponse).Payload.ToStringUtf8()
            .Should().Be("stuck-done");
    }

    private const string Spec = """
    {
      "openapi": "3.0.3",
      "paths": {
        "/player/ban": { "post": { "operationId": "player_ban", "x-croupier-function": true } }
      }
    }
    """;

    private static CroupierClient NewDisposedClient(string agentAddr)
    {
        var client = new CroupierClient(new ClientConfig { AgentAddr = agentAddr });
        client.Dispose();
        return client;
    }

    [Fact]
    public void OpenAPIImporter_RegisterFailure_ThrowsWrappedError()
    {
        // A disposed client makes RegisterFunction throw ObjectDisposedException;
        // without ContinueOnError the importer wraps it as InvalidOperationException and rethrows.
        using var client = NewDisposedClient(_agent.Address);
        var action = () => OpenAPIImporter.RegisterFromOpenAPI(
            client, Spec, null, id => (ctx, payload) => Task.FromResult("{}"));

        action.Should().Throw<InvalidOperationException>()
            .WithMessage("register function player_ban failed*")
            .WithInnerException<ObjectDisposedException>();
    }

    [Fact]
    public void OpenAPIImporter_RegisterFailure_ContinueOnErrorSkips()
    {
        // With ContinueOnError=true a registration failure only skips; the registered list comes back (empty here).
        using var client = NewDisposedClient(_agent.Address);
        var registered = OpenAPIImporter.RegisterFromOpenAPI(
            client, Spec,
            new OpenAPIImportOptions { ContinueOnError = true },
            id => (ctx, payload) => Task.FromResult("{}"));

        registered.Should().BeEmpty();
    }
}
