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

using System.Text.Json;
using Croupier.Sdk.Models;

namespace Croupier.Sdk.Configuration;

/// <summary>
/// The client configuration provider interface
/// </summary>
public interface ICroupierConfigProvider
{
    /// <summary>
    /// Gets the client configuration
    /// </summary>
    ClientConfig GetConfig();
}

/// <summary>
/// The environment-variable configuration provider
/// </summary>
public class EnvironmentConfigProvider : ICroupierConfigProvider
{
    private readonly string? _prefix;

    /// <summary>
    /// Creates the environment-variable configuration provider
    /// </summary>
    /// <param name="prefix">The environment-variable prefix (default: CROUPIER_)</param>
    public EnvironmentConfigProvider(string? prefix = null)
    {
        _prefix = prefix ?? "CROUPIER_";
    }

    /// <summary>
    /// Gets the configuration
    /// </summary>
    public ClientConfig GetConfig()
    {
        return new ClientConfig
        {
            AgentAddr = GetEnv("AGENT_ADDR", "127.0.0.1:19091") ?? "127.0.0.1:19091",
            ServiceId = GetEnv("SERVICE_ID", "csharp-service") ?? "csharp-service",
            AgentId = GetEnv("AGENT_ID"),
            ServiceVersion = GetEnv("SERVICE_VERSION", "1.0.0") ?? "1.0.0",
            GameId = GetEnv("GAME_ID", "default-game") ?? "default-game",
            Env = GetEnv("ENV", "development") ?? "development",
            ControlAddr = GetEnv("CONTROL_ADDR"),
            Insecure = GetEnvBool("INSECURE", true),
            CertFile = GetEnv("CERT_FILE"),
            KeyFile = GetEnv("KEY_FILE"),
            CaFile = GetEnv("CA_FILE"),
            ServerName = GetEnv("SERVER_NAME"),
            ProviderLang = GetEnv("PROVIDER_LANG", "csharp") ?? "csharp",
            ProviderSdk = GetEnv("PROVIDER_SDK", "croupier-csharp-sdk") ?? "croupier-csharp-sdk",
            AuthToken = GetEnv("AUTH_TOKEN"),
            TimeoutSeconds = GetEnvInt("TIMEOUT_SECONDS", 30),
            HeartbeatIntervalSeconds = GetEnvInt("HEARTBEAT_INTERVAL_SECONDS", 60),
            AutoReconnect = GetEnvBool("AUTO_RECONNECT", true),
            ReconnectIntervalSeconds = GetEnvInt("RECONNECT_INTERVAL_SECONDS", 5),
            ReconnectMaxAttempts = GetEnvInt("RECONNECT_MAX_ATTEMPTS", 0),
            MaxConcurrentMessages = GetEnvInt("MAX_CONCURRENT_MESSAGES", 100),
            MaxMessageSize = GetEnvInt("MAX_MESSAGE_SIZE", 4 * 1024 * 1024),
            DisableLogging = GetEnvBool("DISABLE_LOGGING", false),
            DebugLogging = GetEnvBool("DEBUG_LOGGING", false),
            LogLevel = GetEnv("LOG_LEVEL", "INFO") ?? "INFO",
            EnableFileTransfer = GetEnvBool("ENABLE_FILE_TRANSFER", false),
            MaxFileSize = GetEnvInt("MAX_FILE_SIZE", 10 * 1024 * 1024)
        };
    }

    private string? GetEnv(string name, string? defaultValue = null)
    {
        var value = Environment.GetEnvironmentVariable(_prefix + name);
        return value ?? defaultValue;
    }

    private bool GetEnvBool(string name, bool defaultValue)
    {
        var value = GetEnv(name);
        if (string.IsNullOrEmpty(value))
            return defaultValue;

        return value.Equals("true", StringComparison.OrdinalIgnoreCase) ||
               value.Equals("1", StringComparison.OrdinalIgnoreCase);
    }

    private int GetEnvInt(string name, int defaultValue)
    {
        var value = GetEnv(name);
        return int.TryParse(value, out var result) ? result : defaultValue;
    }
}

/// <summary>
/// The JSON-file configuration provider
/// </summary>
public class JsonFileConfigProvider : ICroupierConfigProvider
{
    private readonly string _filePath;

    /// <summary>
    /// Creates the JSON-file configuration provider
    /// </summary>
    /// <param name="filePath">The JSON configuration file path</param>
    public JsonFileConfigProvider(string filePath)
    {
        _filePath = filePath ?? throw new ArgumentNullException(nameof(filePath));
    }

    /// <summary>
    /// Gets the configuration
    /// </summary>
    public ClientConfig GetConfig()
    {
        if (!File.Exists(_filePath))
            throw new FileNotFoundException($"Configuration file not found: {_filePath}");

        var json = File.ReadAllText(_filePath);

        // AUD-104: standard JSON parsing (System.Text.Json). The previous per-property regex extraction caused
        // truncated string values containing commas, nested objects like Headers to fail reflection assignment and throw,
        // left escape sequences unhandled, and gave no locatable diagnostics for syntax errors.
        var options = new JsonSerializerOptions
        {
            PropertyNameCaseInsensitive = true,
            ReadCommentHandling = JsonCommentHandling.Skip,
            AllowTrailingCommas = true
        };

        try
        {
            return JsonSerializer.Deserialize<ClientConfig>(json, options) ?? new ClientConfig();
        }
        catch (JsonException ex)
        {
            // syntax and type errors both carry the file path and line/column, pointing straight at the config-file problem.
            throw new FormatException(
                $"Invalid configuration JSON in {_filePath} (line {ex.LineNumber}, position {ex.BytePositionInLine}): {ex.Message}",
                ex);
        }
    }
}

/// <summary>
/// The in-memory configuration provider
/// </summary>
public class MemoryConfigProvider : ICroupierConfigProvider
{
    private readonly ClientConfig _config;

    /// <summary>
    /// Creates the in-memory configuration provider
    /// </summary>
    /// <param name="config">The configuration object</param>
    public MemoryConfigProvider(ClientConfig config)
    {
        _config = config ?? throw new ArgumentNullException(nameof(config));
    }

    /// <summary>
    /// Gets the configuration
    /// </summary>
    public ClientConfig GetConfig() => _config;
}
