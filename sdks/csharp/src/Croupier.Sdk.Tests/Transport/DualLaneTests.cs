// Copyright 2025 Croupier Authors
// Licensed under the Apache License, Version 2.0

using System.Diagnostics;
using System.Net;
using System.Net.Sockets;
using System.Text;
using Croupier.Sdk.Transport;
using FluentAssertions;
using Xunit;
using Xunit.Abstractions;

namespace Croupier.Sdk.Tests.Transport;

/// <summary>
/// Dual-lane dispatch (CR-FIX-08, control priority): heartbeats stay reachable under a business traffic flood.
///
/// Regression background: with business and control sharing one queue, a handler flood fills the queue -> heartbeats get
/// fail-fast rejected -> the agent declares the session dead -> overload escalates into a connection meltdown. With dual lanes,
/// control messages (heartbeat/register/drain) run on a dedicated single-worker lane and are never rejected.
/// Same golden scenario as Go/JS/Java/Python (heartbeat latency ceiling under business saturation).
/// </summary>
public class DualLaneTests
{
    private readonly ITestOutputHelper _output;

    public DualLaneTests(ITestOutputHelper output)
    {
        _output = output;
    }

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

    private static async Task<Protocol.ParsedMessage> ReadParsedFrameAsync(NetworkStream stream)
    {
        var header = new byte[4];
        var off = 0;
        while (off < header.Length)
        {
            var n = await stream.ReadAsync(header.AsMemory(off));
            if (n == 0) throw new EndOfStreamException();
            off += n;
        }
        var len = (header[0] << 24) | (header[1] << 16) | (header[2] << 8) | header[3];
        var payload = new byte[len];
        off = 0;
        while (off < payload.Length)
        {
            var n = await stream.ReadAsync(payload.AsMemory(off));
            if (n == 0) throw new EndOfStreamException();
            off += n;
        }
        return Protocol.ParseMessage(payload);
    }

    /// <summary>Reads the response for the target req_id within the deadline (out-of-order frames skipped).</summary>
    private static async Task<Protocol.ParsedMessage?> TryReadResponseForAsync(
        NetworkStream stream, int reqId, TimeSpan deadline)
    {
        var sw = Stopwatch.StartNew();
        while (sw.Elapsed < deadline)
        {
            Protocol.ParsedMessage frame;
            try
            {
                frame = await ReadParsedFrameAsync(stream).WaitAsync(deadline - sw.Elapsed);
            }
            catch (TimeoutException)
            {
                return null;
            }
            if (frame.ReqId == reqId) return frame;
        }
        return null;
    }

    [Fact]
    public void IsControlRequest_Classification_MatchesCrossLanguageSet()
    {
        int[] control =
        {
            Protocol.MsgRegisterRequest,
            Protocol.MsgHeartbeatRequest,
            Protocol.MsgRegisterCapabilitiesReq,
            Protocol.MsgRegisterClientRequest,
            Protocol.MsgClientHeartbeatRequest,
            Protocol.MsgProviderConnectRequest,
            Protocol.MsgProviderHeartbeatRequest,
            Protocol.MsgProviderDrainRequest,
        };
        foreach (var msgId in control)
        {
            Protocol.IsControlRequest(msgId).Should().BeTrue($"0x{msgId:X6} is a control message");
        }
        foreach (var msgId in new[]
                 {
                     Protocol.MsgInvokeRequest,
                     Protocol.MsgInvokeResponse,
                     Protocol.MsgStartTaskRequest,
                     Protocol.MsgCancelTaskRequest,
                 })
        {
            Protocol.IsControlRequest(msgId).Should().BeFalse($"0x{msgId:X6} is a business message");
        }
    }

    [Fact]
    public async Task Heartbeat_SurvivesBusinessSaturation()
    {
        using var server = new TcpListener(IPAddress.Loopback, 0);
        server.Start();
        var port = ((IPEndPoint)server.LocalEndpoint).Port;

        var serverReady = new TaskCompletionSource<NetworkStream>(TaskCreationOptions.RunContinuationsAsynchronously);
        var serverCts = new CancellationTokenSource();
        var serverTask = Task.Run(async () =>
        {
            try
            {
                var client = await server.AcceptTcpClientAsync();
                serverReady.SetResult(client.GetStream());
                // Keep the stream open until the test ends; frame I/O is driven by the main test.
                await Task.Delay(TimeSpan.FromSeconds(30), serverCts.Token);
            }
            catch (OperationCanceledException)
            {
                // Test finished.
            }
        });

        using var transport = new TCPTransport($"127.0.0.1:{port}", connectTimeoutMs: 3000);
        transport.Connect();

        // Business handler: holds the business lane until released; control frames get an immediate pong.
        var businessGate = new TaskCompletionSource(TaskCreationOptions.RunContinuationsAsynchronously);
        var businessEntered = new TaskCompletionSource(TaskCreationOptions.RunContinuationsAsynchronously);
        transport.SetInboundRequestHandler(async (msgId, reqId, body) =>
        {
            if (Protocol.IsControlRequest(msgId))
            {
                return Encoding.UTF8.GetBytes("pong");
            }
            businessEntered.TrySetResult();
            await businessGate.Task;
            return Array.Empty<byte>();
        });

        var stream = await serverReady.Task.WaitAsync(TimeSpan.FromSeconds(5));

        // Saturate the business lane: send 2x capacity back to back (in-flight + queue counts must overflow).
        int capacity = Math.Max(2, Environment.ProcessorCount) * 4;
        for (int i = 0; i < capacity * 2; i++)
        {
            await WriteFrameAsync(stream, Protocol.MsgInvokeRequest, 1000 + i, Array.Empty<byte>());
        }
        var entered = await Task.WhenAny(businessEntered.Task, Task.Delay(TimeSpan.FromSeconds(5)));
        entered.Should().Be(businessEntered.Task, "business handler should have started");

        // Heartbeat during the flood: the control lane must answer immediately (latency ceiling 2s).
        var start = Stopwatch.StartNew();
        await WriteFrameAsync(stream, Protocol.MsgProviderHeartbeatRequest, 900, Array.Empty<byte>());
        var hb = await TryReadResponseForAsync(stream, 900, TimeSpan.FromSeconds(2));
        hb.Should().NotBeNull("heartbeat response must arrive during business saturation");
        var heartbeat = hb!.Value;
        heartbeat.MsgId.Should().Be(Protocol.MsgProviderHeartbeatResponse);
        heartbeat.ReqId.Should().Be(900);
        Encoding.UTF8.GetString(heartbeat.Body).Should().Be("pong");
        _output.WriteLine($"heartbeat answered in {start.ElapsedMilliseconds}ms under saturation");
        start.ElapsedMilliseconds.Should().BeLessThan(2000, "control lane too slow under load");

        // Control: business queue full -> new business requests fail-fast with an empty response.
        await WriteFrameAsync(stream, Protocol.MsgInvokeRequest, 9001, Array.Empty<byte>());
        var ff = await TryReadResponseForAsync(stream, 9001, TimeSpan.FromSeconds(2));
        ff.Should().NotBeNull("saturated business lane must fast-fail with a frame");
        ff!.Value.Body.Should().BeEmpty("fast-fail must carry an empty body");

        // Release the gated business handler and wrap up (serverTask is reaped by the CTS, not awaited).
        businessGate.TrySetResult();
        transport.Dispose();
        serverCts.Cancel();
        try
        {
            await serverTask.WaitAsync(TimeSpan.FromSeconds(5));
        }
        catch (OperationCanceledException)
        {
            // Expected shutdown path.
        }
    }
}
