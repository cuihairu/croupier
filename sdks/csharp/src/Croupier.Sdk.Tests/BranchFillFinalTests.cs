// Copyright 2025 Croupier Authors
// Licensed under the Apache License, Version 2.0

using Croupier.Sdk.Configuration;
using FluentAssertions;
using Xunit;

namespace Croupier.Sdk.Tests;

/// <summary>
/// Coverage boost tests (final round): remaining branches of EnvironmentConfigProvider bool/int parsing
/// (parse failure falls back to the default, case-insensitive truthy values, non-0/1 digit strings fall back to false).
/// </summary>
public sealed class BranchFillFinalTests
{
    [Fact]
    public void EnvironmentConfigProvider_BoolAndIntParsingEdges()
    {
        // Exclusive prefix to avoid env var read/write races with other test classes.
        const string prefix = "BRANCHFILL_";
        Environment.SetEnvironmentVariable(prefix + "TIMEOUT_SECONDS", "not-a-number");
        Environment.SetEnvironmentVariable(prefix + "HEARTBEAT_INTERVAL_SECONDS", "12.5");
        Environment.SetEnvironmentVariable(prefix + "INSECURE", "TRUE");
        Environment.SetEnvironmentVariable(prefix + "AUTO_RECONNECT", "0");
        Environment.SetEnvironmentVariable(prefix + "DISABLE_LOGGING", "Yes");

        try
        {
            var config = new EnvironmentConfigProvider(prefix).GetConfig();

            // Int parse failure (non-numeric / decimal point) falls back to the default
            config.TimeoutSeconds.Should().Be(30);
            config.HeartbeatIntervalSeconds.Should().Be(60);

            // Bool parse: case-insensitive true; values other than true/1 all count as false
            config.Insecure.Should().BeTrue();
            config.AutoReconnect.Should().BeFalse();
            config.DisableLogging.Should().BeFalse();
        }
        finally
        {
            Environment.SetEnvironmentVariable(prefix + "TIMEOUT_SECONDS", null);
            Environment.SetEnvironmentVariable(prefix + "HEARTBEAT_INTERVAL_SECONDS", null);
            Environment.SetEnvironmentVariable(prefix + "INSECURE", null);
            Environment.SetEnvironmentVariable(prefix + "AUTO_RECONNECT", null);
            Environment.SetEnvironmentVariable(prefix + "DISABLE_LOGGING", null);
        }
    }
}
