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

using System.Net;
using System.Net.Sockets;
using System.Reflection;
using System.Text;
using Croupier.Sdk.Transport;
using FluentAssertions;
using Xunit;

namespace Croupier.Sdk.Tests.Transport;

/// <summary>
/// TCPTransport low-coverage branch supplemental tests: the sync Call, the inbound response write failure, the read loop's general exception,
/// the inbound queue saturation, and the exception swallowing after the inbound limiter's cancel/dispose.
/// </summary>
public sealed class CoverageBoost5TransportTests
{
    private static async Task WriteFrameAsync(NetworkStream stream, int msgId, int reqId, byte[] body)
    {
        var payload = Protocol.NewMessage(msgId, reqId, body);
        var header = new byte[4];
        var len = payload.Length;
        header[0] = (byte)(len >> 24);
        header[1] = (byte)(len >> 16);
        header[2] = (byte)(len >> 8);
        header[3] = (byte)len;
        await stream.WriteAsync(header);
        await stream.WriteAsync(payload);
        await stream.FlushAsync();
    }

    private static async Task<(int MsgId, int ReqId, byte[] Body)> ReadFrameAsync(NetworkStream stream)
    {
        var header = new byte[4];
        await ReadExactAsync(stream, header);
        var len = (header[0] << 24) | (header[1] << 16) | (header[2] << 8) | header[3];
        var payload = new byte[len];
        await ReadExactAsync(stream, payload);
        var parsed = Protocol.ParseMessage(payload);
        return (parsed.MsgId, parsed.ReqId, parsed.Body);
    }

    private static async Task ReadExactAsync(NetworkStream stream, byte[] buffer)
    {
        var off = 0;
        while (off < buffer.Length)
        {
            var n = await stream.ReadAsync(buffer.AsMemory(off));
            if (n == 0)
            {
                throw new EndOfStreamException();
            }
            off += n;
        }
    }

    private static object GetField(TCPTransport transport, string name) =>
        typeof(TCPTransport).GetField(name, BindingFlags.NonPublic | BindingFlags.Instance)!.GetValue(transport)!;

    private static void SetField(TCPTransport transport, string name, object? value) =>
        typeof(TCPTransport).GetField(name, BindingFlags.NonPublic | BindingFlags.Instance)!.SetValue(transport, value);

    [Fact]
    public void Call_SynchronousRoundTrip_ReturnsResponseBody()
    {
        using var server = new TcpListener(IPAddress.Loopback, 0);
        server.Start();
        var port = ((IPEndPoint)server.LocalEndpoint).Port;

        var serverTask = Task.Run(async () =>
        {
            using var client = await server.AcceptTcpClientAsync();
            using var stream = client.GetStream();
            var (msgId, reqId, _) = await ReadFrameAsync(stream);
            Protocol.IsRequest(msgId).Should().BeTrue();
            await WriteFrameAsync(stream, Protocol.GetResponseMsgId(msgId), reqId,
                Encoding.UTF8.GetBytes("sync-pong"));
        });

        using var transport = new TCPTransport($"127.0.0.1:{port}", timeoutMs: 5000, connectTimeoutMs: 3000);
        transport.Connect();

        var response = transport.Call(Protocol.MsgInvokeRequest, Encoding.UTF8.GetBytes("{}"));

        Encoding.UTF8.GetString(response).Should().Be("sync-pong");
        serverTask.Wait(TimeSpan.FromSeconds(5)).Should().BeTrue();
    }

    [Fact]
    public async Task InboundResponse_WhenStreamDisposedDuringHandler_IsSwallowed()
    {
        using var server = new TcpListener(IPAddress.Loopback, 0);
        server.Start();
        var port = ((IPEndPoint)server.LocalEndpoint).Port;

        var serverTask = Task.Run(async () =>
        {
            using var client = await server.AcceptTcpClientAsync();
            using var stream = client.GetStream();
            await WriteFrameAsync(stream, Protocol.MsgInvokeRequest, 91, Encoding.UTF8.GetBytes("{}"));
            // wait for the peer to disconnect (after the write failure the transport stays alive but replies no more frames).
            var buffer = new byte[16];
            await stream.ReadAsync(buffer.AsMemory());
        });

        using var transport = new TCPTransport($"127.0.0.1:{port}", timeoutMs: 5000, connectTimeoutMs: 3000);
        transport.SetInboundRequestHandler((msgId, reqId, body) =>
        {
            // dispose the underlying stream while the handler is running, failing the response write (HandleInboundRequest's
            // WriteFrameAsync catch branch).
            var streamField = typeof(TCPTransport).GetField("_stream",
                BindingFlags.NonPublic | BindingFlags.Instance)!;
            ((NetworkStream)streamField.GetValue(transport)!).Dispose();
            return Task.FromResult<byte[]>(Encoding.UTF8.GetBytes("late-response"));
        });
        transport.Connect();

        // must not throw; the server eventually sees the connection close.
        (await Task.WhenAny(serverTask, Task.Delay(TimeSpan.FromSeconds(5))) == serverTask)
            .Should().BeTrue();
    }

    [Fact]
    public async Task ReadLoop_ConnectionReset_DisconnectsWithoutCrash()
    {
        using var server = new TcpListener(IPAddress.Loopback, 0);
        server.Start();
        var port = ((IPEndPoint)server.LocalEndpoint).Port;

        var resetTask = Task.Run(async () =>
        {
            using var client = await server.AcceptTcpClientAsync();
            // RST only after the peer's read loop is ready, avoiding a reset during connection setup that would make Connect throw a timeout.
            await Task.Delay(200);
            // Linger(true, 0) + Close triggers an RST, putting the peer's read loop into the general-exception branch.
            client.LingerState = new LingerOption(true, 0);
            client.Close();
        });

        using var transport = new TCPTransport($"127.0.0.1:{port}", timeoutMs: 5000, connectTimeoutMs: 3000);
        transport.Connect();

        var deadline = DateTime.UtcNow + TimeSpan.FromSeconds(5);
        while (transport.IsConnected && DateTime.UtcNow < deadline)
        {
            await Task.Delay(50);
        }
        transport.IsConnected.Should().BeFalse();
        await resetTask;
    }

    [Fact]
    public async Task DispatchInbound_QueueSaturated_RespondsWithEmptyBody()
    {
        using var server = new TcpListener(IPAddress.Loopback, 0);
        server.Start();
        var port = ((IPEndPoint)server.LocalEndpoint).Port;

        var serverTask = Task.Run(async () =>
        {
            using var client = await server.AcceptTcpClientAsync();
            using var stream = client.GetStream();
            await WriteFrameAsync(stream, Protocol.MsgInvokeRequest, 92, Encoding.UTF8.GetBytes("{}"));
            var (msgId, _, body) = await ReadFrameAsync(stream);
            Protocol.GetResponseMsgId(Protocol.MsgInvokeRequest).Should().Be(msgId);
            return body.Length;
        });

        using var transport = new TCPTransport($"127.0.0.1:{port}", timeoutMs: 5000, connectTimeoutMs: 3000);
        transport.SetInboundRequestHandler((msgId, reqId, body) =>
            Task.FromResult<byte[]>(Encoding.UTF8.GetBytes("should-not-be-used")));
        // the saturation must be set up before Connect: once Connect starts the receive loop the server immediately sends a request frame;
        // on a fast machine/CI the receive loop may finish dispatching before this thread's SetField (the historical flaky root cause).
        // no code resets _inboundQueued during connection, so the pre-injection still holds when the frame arrives.
        SetField(transport, "_inboundQueued", int.MaxValue - 1);
        transport.Connect();

        var bodyLength = await serverTask.WaitAsync(TimeSpan.FromSeconds(5));
        bodyLength.Should().Be(0);
    }

    [Fact]
    public async Task DispatchInbound_LimiterDisposed_SwallowsErrorWithoutResponse()
    {
        using var server = new TcpListener(IPAddress.Loopback, 0);
        server.Start();
        var port = ((IPEndPoint)server.LocalEndpoint).Port;

        var serverTask = Task.Run(async () =>
        {
            using var client = await server.AcceptTcpClientAsync();
            using var stream = client.GetStream();
            await WriteFrameAsync(stream, Protocol.MsgInvokeRequest, 93, Encoding.UTF8.GetBytes("{}"));
            // no response frame should arrive: a read timeout counts as passing.
            using var timeoutCts = new CancellationTokenSource(TimeSpan.FromMilliseconds(800));
            var buffer = new byte[16];
            try
            {
                await stream.ReadAsync(buffer.AsMemory(), timeoutCts.Token);
                return false;
            }
            catch (OperationCanceledException)
            {
                return true;
            }
        });

        using var transport = new TCPTransport($"127.0.0.1:{port}", timeoutMs: 5000, connectTimeoutMs: 3000);
        transport.SetInboundRequestHandler((msgId, reqId, body) => Task.FromResult<byte[]>(body));

        // fill the limiter's whole quota first, so the inbound dispatch's WaitAsync necessarily queues instead of passing through immediately.
        // otherwise on a fast machine the handler may complete and write the response frame before Dispose (the historical flaky root cause).
        var limiter = (SemaphoreSlim)GetField(transport, "_inboundLimiter");
        while (limiter.Wait(0)) { }

        transport.Connect();
        // dispose the limiter (without cancelling the token): the queued lambda's WaitAsync throws ObjectDisposedException,
        // taking DispatchInbound's catch (Exception) branch.
        limiter.Dispose();

        var noResponse = await serverTask.WaitAsync(TimeSpan.FromSeconds(5));
        noResponse.Should().BeTrue();
    }

    [Fact]
    public async Task DispatchInbound_CanceledWhileWaitingForLimiter_SwallowsCancellation()
    {
        using var server = new TcpListener(IPAddress.Loopback, 0);
        server.Start();
        var port = ((IPEndPoint)server.LocalEndpoint).Port;

        var limiterSlots = Math.Max(2, Environment.ProcessorCount);
        var handlerEntered = new TaskCompletionSource(TaskCreationOptions.RunContinuationsAsynchronously);
        var handlerRelease = new TaskCompletionSource(TaskCreationOptions.RunContinuationsAsynchronously);

        var serverTask = Task.Run(async () =>
        {
            using var client = await server.AcceptTcpClientAsync();
            using var stream = client.GetStream();
            // fill all the limiter's slots, then send one more to make it queue on WaitAsync.
            for (var i = 0; i <= limiterSlots; i++)
            {
                await WriteFrameAsync(stream, Protocol.MsgInvokeRequest, 200 + i,
                    Encoding.UTF8.GetBytes($"{{\"slot\":{i}}}"));
            }
            await Task.Delay(TimeSpan.FromSeconds(3));
        });

        using var transport = new TCPTransport($"127.0.0.1:{port}", timeoutMs: 5000, connectTimeoutMs: 3000);
        var entered = 0;
        transport.SetInboundRequestHandler(async (msgId, reqId, body) =>
        {
            if (Interlocked.Increment(ref entered) == 1)
            {
                handlerEntered.TrySetResult();
            }
            await handlerRelease.Task;
            return body;
        });
        transport.Connect();

        await handlerEntered.Task.WaitAsync(TimeSpan.FromSeconds(5));
        await Task.Delay(300); // lets the limiterSlots+1-th request enter the WaitAsync queue.
        ((CancellationTokenSource)GetField(transport, "_readLoopCts")).Cancel();
        handlerRelease.TrySetResult();

        // must not crash: the transport can still be disposed normally and the read loop exits.
        var action = () => Task.Run(() => transport.Dispose());
        await action.Should().NotThrowAsync();
        await serverTask;
    }
}
