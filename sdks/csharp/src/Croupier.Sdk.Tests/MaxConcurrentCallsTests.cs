using Croupier.Sdk.Models;
using Xunit;

namespace Croupier.Sdk.Tests;

/// <summary>
/// Single-threaded game server compat: config surface checks for MaxConcurrentCalls=1 (serial mode).
/// </summary>
public class MaxConcurrentCallsTests
{
    [Fact]
    public void DefaultIsUnlimited()
    {
        var config = new ClientConfig();
        Assert.Equal(0, config.MaxConcurrentCalls);
    }

    [Fact]
    public void SerialModeIsConfigurable()
    {
        var config = new ClientConfig { MaxConcurrentCalls = 1 };
        Assert.Equal(1, config.MaxConcurrentCalls);
    }
}
