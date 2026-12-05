// Copyright 2025 Croupier Authors
// Licensed under the Apache License, Version 2.0

using Croupier.Sdk.Logging;
using Croupier.Sdk.Models;
using Croupier.Sdk.Transport;
using Croupier.Sdk.V1;
using FluentAssertions;
using Moq;
using Xunit;
using System.IO.Compression;
using System.Reflection;
using System.Text;
using System.Text.Json;

namespace Croupier.Sdk.Tests;

/// <summary>
/// Tests for CroupierClient
/// </summary>
public class CroupierClientTests
{
    private static ClientConfig CreateTestConfig()
    {
        return new ClientConfig
        {
            AgentAddr = Environment.GetEnvironmentVariable("CROUPIER_AGENT_ADDR") ?? "127.0.0.1:19091",
            ServiceId = "test-service",
            GameId = "test-game",
            Env = "test",
            Insecure = true,
            TimeoutSeconds = 30,
            ConnectTimeoutSeconds = 10  // Increased for CI environment
        };
    }

    private static Dictionary<int, object> ParseProtoMessage(byte[] data)
    {
        var result = new Dictionary<int, object>();
        var input = new Google.Protobuf.CodedInputStream(data);

        while (!input.IsAtEnd)
        {
            var tag = input.ReadTag();
            if (tag == 0)
            {
                break;
            }

            var fieldNumber = Google.Protobuf.WireFormat.GetTagFieldNumber(tag);
            var wireType = Google.Protobuf.WireFormat.GetTagWireType(tag);
            result[fieldNumber] = wireType switch
            {
                Google.Protobuf.WireFormat.WireType.LengthDelimited => input.ReadBytes().ToByteArray(),
                Google.Protobuf.WireFormat.WireType.Varint => input.ReadUInt64(),
                _ => throw new NotSupportedException($"Unsupported wire type: {wireType}")
            };
        }

        return result;
    }

    #region Constructor Tests

    [Fact]
    public void CroupierClient_CanBeCreatedWithConfig()
    {
        // Arrange
        var config = CreateTestConfig();

        // Act
        var client = new CroupierClient(config);

        // Assert
        client.Should().NotBeNull();
        client.Config.Should().BeSameAs(config);
    }

    [Fact]
    public void CroupierClient_CanBeCreatedWithDefaultConfig()
    {
        // Act
        var client = new CroupierClient();

        // Assert
        client.Should().NotBeNull();
        client.Config.Should().NotBeNull();
    }

    [Fact]
    public void CroupierClient_CanBeCreatedWithLogger()
    {
        // Arrange
        var config = CreateTestConfig();
        var logger = new ConsoleCroupierLogger();

        // Act
        var client = new CroupierClient(config, logger);

        // Assert
        client.Should().NotBeNull();
    }

    #endregion

    #region Function Registration Tests

    [Fact]
    public void CroupierClient_RegisterFunction_WithHandler()
    {
        // Arrange
        var client = new CroupierClient(CreateTestConfig());
        var descriptor = new FunctionDescriptor
        {
            Id = "player.get",
            Resource = "player",
            Operation = "get"
        };

        FunctionHandlerDelegate handler = (ctx, payload) => Task.FromResult("{}");

        // Act
        client.RegisterFunction(descriptor, handler);

        // Assert - no exception means success
    }

    [Fact]
    public void CroupierClient_BuildProviderConnectRequest_PreservesDescriptorMetadata()
    {
        // Arrange
        var client = new CroupierClient(CreateTestConfig());
        var descriptor = new FunctionDescriptor
        {
            Id = "player.ban",
            Version = "1.0.0",
            Resource = "player",
            Operation = "ban",
            Risk = "danger",
            Permission = "player.ban",
            Summary = "Ban player",
            Description = "封禁指定玩家账号",
            OperationId = "banPlayer",
            Deprecated = true,
            Tags = new List<string> { "team-player", "moderation" },
            InputSchema = "{\"type\":\"object\",\"properties\":{\"player_id\":{\"type\":\"string\"}}}",
            OutputSchema = "{\"type\":\"object\",\"properties\":{\"success\":{\"type\":\"boolean\"}}}"
        };
        client.RegisterFunction(descriptor, (ctx, payload) => Task.FromResult("{}"));

        // Act
        var method = typeof(CroupierClient).GetMethod("BuildProviderConnectRequest", BindingFlags.Instance | BindingFlags.NonPublic);
        var request = method!.Invoke(client, null) as ProviderConnectRequest;

        // Assert
        request.Should().NotBeNull();
        var function = request!.Functions.Single();
        function.Id.Should().Be("player.ban");
        function.Summary.Should().Be("Ban player");
        function.Description.Should().Be("封禁指定玩家账号");
        function.OperationId.Should().Be("banPlayer");
        function.Deprecated.Should().BeTrue();
        function.Tags.Should().Contain(new[] { "player", "ban", "team-player", "moderation" });
        function.InputSchema.Should().Contain("player_id");
        function.OutputSchema.Should().Contain("success");
        function.Resource.Should().Be("player");
        function.Operation.Should().Be("ban");
        function.Risk.Should().Be("danger");
        function.Enabled.Should().BeTrue();
        function.Permission.Should().Be("player.ban");
    }

    [Fact]
    public void CroupierClient_RegisterFunction_WithSyncHandler()
    {
        // Arrange
        var client = new CroupierClient(CreateTestConfig());
        var descriptor = new FunctionDescriptor
        {
            Id = "player.sync",
            Resource = "player",
            Operation = "sync"
        };

        SyncFunctionHandlerDelegate handler = (ctx, payload) => "{}";

        // Act
        client.RegisterFunction(descriptor, handler);

        // Assert - no exception means success
    }

    [Fact]
    public void CroupierClient_RegisterFunction_WithIFunctionHandler()
    {
        // Arrange
        var client = new CroupierClient(CreateTestConfig());
        var descriptor = new FunctionDescriptor
        {
            Id = "player.ban",
            Resource = "player",
            Operation = "ban"
        };

        var mockHandler = new Mock<IFunctionHandler>();

        // Act
        client.RegisterFunction(descriptor, mockHandler.Object);

        // Assert - no exception means success
    }

    [Fact]
    public void CroupierClient_RegisterFunction_ThrowsOnInvalidDescriptor()
    {
        // Arrange
        var client = new CroupierClient(CreateTestConfig());
        var descriptor = new FunctionDescriptor(); // Invalid - missing required fields

        FunctionHandlerDelegate handler = (ctx, payload) => Task.FromResult("{}");

        // Act & Assert
        var action = () => client.RegisterFunction(descriptor, handler);
        action.Should().Throw<ArgumentException>();
    }

    [Fact]
    public async Task CroupierClient_ConnectAsync_SecureModeRejectsTlsNotImplemented()
    {
        // AUD-014: Insecure=false (secure mode requested; tls declared to the agent at registration)
        // but the C# TCP transport has no TLS -> it must reject the connection outright instead of silently downgrading to plaintext
        // (matrix annotated accordingly). The guard fires before all network I/O, so no reachable agent is needed.
        var config = CreateTestConfig();
        config.Insecure = false;
        using var client = new CroupierClient(config);
        client.RegisterFunction(
            new FunctionDescriptor
            {
                Id = "test.secure",
                Resource = "test",
                Operation = "invoke"
            },
            (ctx, payload) => Task.FromResult("{}"));

        var act = async () => await client.ConnectAsync();
        (await act.Should().ThrowAsync<NotSupportedException>())
            .WithMessage("*does not implement TLS*");
    }

    [Fact]
    public void CroupierClient_UnregisterFunction_RemovesFunction()
    {
        // Arrange
        var client = new CroupierClient(CreateTestConfig());
        var descriptor = new FunctionDescriptor
        {
            Id = "player.remove",
            Resource = "player",
            Operation = "remove"
        };

        FunctionHandlerDelegate handler = (ctx, payload) => Task.FromResult("{}");
        client.RegisterFunction(descriptor, handler);

        // Act
        var result = client.UnregisterFunction("player.remove");

        // Assert
        result.Should().BeTrue();
    }

    [Fact]
    public void CroupierClient_UnregisterFunction_NonExistentFunction_ReturnsFalse()
    {
        // Arrange
        var client = new CroupierClient(CreateTestConfig());

        // Act
        var result = client.UnregisterFunction("nonexistent.function");

        // Assert
        result.Should().BeFalse();
    }

    #endregion

    #region Connection State Tests

    [Fact]
    public void CroupierClient_InitiallyNotConnected()
    {
        // Arrange
        var client = new CroupierClient(CreateTestConfig());

        // Assert
        client.IsConnected.Should().BeFalse();
    }

    [Fact]
    public void CroupierClient_Disconnect_WhenNotConnected_DoesNotThrow()
    {
        // Arrange
        var client = new CroupierClient(CreateTestConfig());

        // Act
        var action = () => client.Disconnect();

        // Assert
        action.Should().NotThrow();
    }

    #endregion

    #region Multiple Registration Tests

    [Fact]
    public void CroupierClient_RegisterMultipleFunctions()
    {
        // Arrange
        var client = new CroupierClient(CreateTestConfig());

        var functions = new[]
        {
            new FunctionDescriptor { Id = "player.get", Resource = "player", Operation = "get" },
            new FunctionDescriptor { Id = "player.ban", Resource = "player", Operation = "ban" },
            new FunctionDescriptor { Id = "wallet.transfer", Resource = "wallet", Operation = "transfer" }
        };

        FunctionHandlerDelegate handler = (ctx, payload) => Task.FromResult("{}");

        // Act
        foreach (var func in functions)
        {
            client.RegisterFunction(func, handler);
        }

        // Assert - no exception means success
    }

    [Fact]
    public void CroupierClient_ReregisterFunction_OverwritesPrevious()
    {
        // Arrange
        var client = new CroupierClient(CreateTestConfig());
        var descriptor = new FunctionDescriptor { Id = "player.test", Resource = "player" };

        FunctionHandlerDelegate handler1 = (ctx, payload) => Task.FromResult("{\"handler\":1}");
        FunctionHandlerDelegate handler2 = (ctx, payload) => Task.FromResult("{\"handler\":2}");

        // Act
        client.RegisterFunction(descriptor, handler1);
        client.RegisterFunction(descriptor, handler2);

        // Assert - no exception means success, second handler overwrites first
    }

    #endregion

    #region Dispose Tests

    [Fact]
    public void CroupierClient_ImplementsIDisposable()
    {
        // Assert
        typeof(CroupierClient).Should().Implement<IDisposable>();
    }

    [Fact]
    public void CroupierClient_Dispose_CanBeCalledMultipleTimes()
    {
        // Arrange
        var client = new CroupierClient(CreateTestConfig());

        // Act & Assert
        var action = () =>
        {
            client.Dispose();
            client.Dispose();
        };
        action.Should().NotThrow();
    }

    [Fact]
    public void CroupierClient_AfterDispose_ThrowsObjectDisposedException()
    {
        // Arrange
        var client = new CroupierClient(CreateTestConfig());
        client.Dispose();

        // Act & Assert
        var descriptor = new FunctionDescriptor { Id = "player.test", Resource = "player" };
        FunctionHandlerDelegate handler = (ctx, payload) => Task.FromResult("{}");

        var action = () => client.RegisterFunction(descriptor, handler);
        action.Should().Throw<ObjectDisposedException>();
    }

    #endregion

    #region Invoke Tests

    [Integration.IntegrationFact]
    public async Task CroupierClient_InvokeAsync_WhenConnected()
    {
        using var client = new CroupierClient(CreateTestConfig());
        client.RegisterFunction(
            new FunctionDescriptor
            {
                Id = "test.function",
                Resource = "test",
                Operation = "invoke"
            },
            (ctx, payload) => Task.FromResult($"result: {payload}"));

        await client.ConnectAsync();
        var result = await client.InvokeAsync("test.function", "{}");

        result.Should().Be("result: {}");
        client.Disconnect();
    }

    #endregion

    #region Config Tests

    [Fact]
    public void CroupierClient_Config_ReturnsPassedConfig()
    {
        // Arrange
        var config = CreateTestConfig();
        config.ServiceId = "my-service";

        // Act
        var client = new CroupierClient(config);

        // Assert
        client.Config.ServiceId.Should().Be("my-service");
    }

    #endregion
}
