#include <gtest/gtest.h>
#include "croupier/sdk/config/client_config_loader.h"
#include "croupier/sdk/croupier_client.h"
#include <fstream>
#include <cstdio>

using namespace croupier::sdk;
using namespace croupier::sdk::config;

// Test fixture: environment variable override tests
class ConfigEnvironmentTest : public ::testing::Test {
protected:
    void SetUp() override {
        loader = std::make_unique<ClientConfigLoader>();
    }

    void TearDown() override {
        // Clear all environment variables set by tests
        UnsetEnv("CROUPIER_GAME_ID");
        UnsetEnv("CROUPIER_ENV");
        UnsetEnv("CROUPIER_SERVICE_ID");
        UnsetEnv("CROUPIER_AGENT_ADDR");
        UnsetEnv("CROUPIER_AUTH_TOKEN");
        UnsetEnv("CROUPIER_INSECURE");
        UnsetEnv("CROUPIER_AUTO_RECONNECT");
        UnsetEnv("CROUPIER_TIMEOUT_SECONDS");
        UnsetEnv("CROUPIER_RECONNECT_INTERVAL_SECONDS");
        UnsetEnv("CROUPIER_RECONNECT_MAX_ATTEMPTS");
        UnsetEnv("CUSTOM_PREFIX_GAME_ID");

        // Clean up test files
        for (const auto& file : test_files) {
            std::remove(file.c_str());
        }
        test_files.clear();
    }

    // Helper: create a temporary test file
    std::string CreateTempFile(const std::string& content) {
        std::string filename = "test_env_config_" + std::to_string(test_files.size()) + ".json";
        std::ofstream file(filename);
        file << content;
        file.close();
        test_files.push_back(filename);
        return filename;
    }

    // Helper: set an environment variable
    void SetEnv(const std::string& name, const std::string& value) {
#ifdef _WIN32
        _putenv_s(name.c_str(), value.c_str());
#else
        setenv(name.c_str(), value.c_str(), 1);
#endif
    }

    // Helper: unset an environment variable
    void UnsetEnv(const std::string& name) {
#ifdef _WIN32
        _putenv_s(name.c_str(), "");
#else
        unsetenv(name.c_str());
#endif
    }

    std::unique_ptr<ClientConfigLoader> loader;
    std::vector<std::string> test_files;
};

// ========== Test cases ==========

TEST_F(ConfigEnvironmentTest, LoadWithEnvironmentOverrideGameId) {
    // RED: test environment variable override of game_id
    std::string base_config = R"({
        "game_id": "base-game",
        "env": "development"
    })";

    std::string config_file = CreateTempFile(base_config);

    // Set environment variables
    SetEnv("CROUPIER_GAME_ID", "env-game-override");

    // Load config; the environment variable should override the file value
    ClientConfig config = loader->LoadWithEnvironmentOverrides(config_file, "CROUPIER_");

    EXPECT_EQ(config.game_id, "env-game-override");
    // Other fields keep their original values
    EXPECT_EQ(config.env, "development");
}

TEST_F(ConfigEnvironmentTest, LoadWithEnvironmentOverrideEnv) {
    // RED: test environment variable override of env
    std::string base_config = R"({
        "game_id": "test-game",
        "env": "development"
    })";

    std::string config_file = CreateTempFile(base_config);

    // Set environment variables
    SetEnv("CROUPIER_ENV", "production");

    ClientConfig config = loader->LoadWithEnvironmentOverrides(config_file, "CROUPIER_");

    EXPECT_EQ(config.env, "production");
    EXPECT_EQ(config.game_id, "test-game");
}

TEST_F(ConfigEnvironmentTest, LoadWithEnvironmentOverrideAgentAddr) {
    // RED: test environment variable override of agent_addr
    std::string base_config = R"({
        "game_id": "test-game",
        "agent_addr": "127.0.0.1:19090"
    })";

    std::string config_file = CreateTempFile(base_config);

    // Set environment variables
    SetEnv("CROUPIER_AGENT_ADDR", "192.168.1.100:8080");

    ClientConfig config = loader->LoadWithEnvironmentOverrides(config_file, "CROUPIER_");

    EXPECT_EQ(config.agent_addr, "192.168.1.100:8080");
}

TEST_F(ConfigEnvironmentTest, LoadWithEnvironmentOverrideAuthToken) {
    // RED: test environment variable override of auth_token
    std::string base_config = R"({
        "game_id": "test-game",
        "auth_token": "base-token"
    })";

    std::string config_file = CreateTempFile(base_config);

    // Set environment variables
    SetEnv("CROUPIER_AUTH_TOKEN", "Bearer env-token-xyz");

    ClientConfig config = loader->LoadWithEnvironmentOverrides(config_file, "CROUPIER_");

    EXPECT_EQ(config.auth_token, "Bearer env-token-xyz");
}

TEST_F(ConfigEnvironmentTest, LoadWithEnvironmentOverrideMultiple) {
    // RED: test multiple environment variables overriding at once
    std::string base_config = R"({
        "game_id": "base-game",
        "env": "development",
        "service_id": "base-service",
        "agent_addr": "127.0.0.1:19090"
    })";

    std::string config_file = CreateTempFile(base_config);

    // Set multiple environment variables
    SetEnv("CROUPIER_GAME_ID", "multi-override-game");
    SetEnv("CROUPIER_ENV", "staging");
    SetEnv("CROUPIER_AGENT_ADDR", "10.0.0.1:9999");

    ClientConfig config = loader->LoadWithEnvironmentOverrides(config_file, "CROUPIER_");

    EXPECT_EQ(config.game_id, "multi-override-game");
    EXPECT_EQ(config.env, "staging");
    EXPECT_EQ(config.agent_addr, "10.0.0.1:9999");
    // Unset fields keep their original values
    EXPECT_EQ(config.service_id, "base-service");
}

TEST_F(ConfigEnvironmentTest, LoadWithEnvironmentOverrideCustomPrefix) {
    // RED: test a custom environment variable prefix
    std::string base_config = R"({
        "game_id": "base-game",
        "env": "development"
    })";

    std::string config_file = CreateTempFile(base_config);

    // Set environment variables using the custom prefix
    SetEnv("CUSTOM_PREFIX_GAME_ID", "custom-prefix-game");

    ClientConfig config = loader->LoadWithEnvironmentOverrides(config_file, "CUSTOM_PREFIX_");

    EXPECT_EQ(config.game_id, "custom-prefix-game");
}

TEST_F(ConfigEnvironmentTest, LoadWithEnvironmentOverrideEmpty) {
    // RED: test that config file values are used when no environment variable is set
    std::string base_config = R"({
        "game_id": "config-file-game",
        "env": "production"
    })";

    std::string config_file = CreateTempFile(base_config);

    // No environment variables set; config file values should be used
    ClientConfig config = loader->LoadWithEnvironmentOverrides(config_file, "CROUPIER_");

    EXPECT_EQ(config.game_id, "config-file-game");
    EXPECT_EQ(config.env, "production");
}

TEST_F(ConfigEnvironmentTest, LoadWithEnvironmentOverrideBooleanInsecure) {
    // RED: test boolean environment variable override - insecure
    std::string base_config = R"({
        "game_id": "test-game",
        "insecure": false
    })";

    std::string config_file = CreateTempFile(base_config);

    // Set to true
    SetEnv("CROUPIER_INSECURE", "true");

    ClientConfig config = loader->LoadWithEnvironmentOverrides(config_file, "CROUPIER_");

    EXPECT_TRUE(config.insecure);
}

TEST_F(ConfigEnvironmentTest, LoadWithEnvironmentOverrideBooleanAutoReconnect) {
    // RED: test boolean environment variable override - auto_reconnect
    std::string base_config = R"({
        "game_id": "test-game",
        "auto_reconnect": false
    })";

    std::string config_file = CreateTempFile(base_config);

    // Set to "1"
    SetEnv("CROUPIER_AUTO_RECONNECT", "1");

    ClientConfig config = loader->LoadWithEnvironmentOverrides(config_file, "CROUPIER_");

    EXPECT_TRUE(config.auto_reconnect);
}

TEST_F(ConfigEnvironmentTest, LoadWithEnvironmentOverrideNumericTimeout) {
    // RED: test numeric environment variable override - timeout_seconds
    std::string base_config = R"({
        "game_id": "test-game",
        "timeout_seconds": 30
    })";

    std::string config_file = CreateTempFile(base_config);

    // Set timeout to 60 seconds
    SetEnv("CROUPIER_TIMEOUT_SECONDS", "60");

    ClientConfig config = loader->LoadWithEnvironmentOverrides(config_file, "CROUPIER_");

    EXPECT_EQ(config.timeout_seconds, 60);
}

TEST_F(ConfigEnvironmentTest, LoadWithEnvironmentOverrideReconnectConfig) {
    // RED: test environment variable override of reconnect settings
    std::string base_config = R"({
        "game_id": "test-game",
        "reconnect_interval_seconds": 5,
        "reconnect_max_attempts": 0
    })";

    std::string config_file = CreateTempFile(base_config);

    // Set reconnect settings
    SetEnv("CROUPIER_RECONNECT_INTERVAL_SECONDS", "10");
    SetEnv("CROUPIER_RECONNECT_MAX_ATTEMPTS", "5");

    ClientConfig config = loader->LoadWithEnvironmentOverrides(config_file, "CROUPIER_");

    EXPECT_EQ(config.reconnect_interval_seconds, 10);
    EXPECT_EQ(config.reconnect_max_attempts, 5);
}

TEST_F(ConfigEnvironmentTest, LoadWithEnvironmentOverrideBooleanVariants) {
    // RED: test various boolean value spellings
    std::string base_config = R"({
        "game_id": "test-game",
        "insecure": false,
        "auto_reconnect": false
    })";

    std::string config_file = CreateTempFile(base_config);

    // Test "yes"
    SetEnv("CROUPIER_INSECURE", "yes");
    // Test "True" (mixed case)
    SetEnv("CROUPIER_AUTO_RECONNECT", "True");

    ClientConfig config = loader->LoadWithEnvironmentOverrides(config_file, "CROUPIER_");

    EXPECT_TRUE(config.insecure);
    EXPECT_TRUE(config.auto_reconnect);
}

TEST_F(ConfigEnvironmentTest, LoadWithEnvironmentOverrideInvalidNumeric) {
    // RED: test that an invalid numeric environment variable keeps the original value
    std::string base_config = R"({
        "game_id": "test-game",
        "timeout_seconds": 30
    })";

    std::string config_file = CreateTempFile(base_config);

    // Set an invalid number
    SetEnv("CROUPIER_TIMEOUT_SECONDS", "not-a-number");

    // The original value should be kept and an error message emitted
    ClientConfig config = loader->LoadWithEnvironmentOverrides(config_file, "CROUPIER_");

    EXPECT_EQ(config.timeout_seconds, 30); // keep the original value
}

TEST_F(ConfigEnvironmentTest, LoadWithEnvironmentOverrideSecurityConfig) {
    // RED: test environment variable override of security settings
    std::string base_config = R"({
        "game_id": "test-game",
        "cert_file": "/path/to/cert.pem",
        "key_file": "/path/to/key.pem"
    })";

    std::string config_file = CreateTempFile(base_config);

    // Set security configuration environment variables
    SetEnv("CROUPIER_CERT_FILE", "/env/path/cert.pem");
    SetEnv("CROUPIER_KEY_FILE", "/env/path/key.pem");
    SetEnv("CROUPIER_CA_FILE", "/env/path/ca.pem");

    ClientConfig config = loader->LoadWithEnvironmentOverrides(config_file, "CROUPIER_");

    EXPECT_EQ(config.cert_file, "/env/path/cert.pem");
    EXPECT_EQ(config.key_file, "/env/path/key.pem");
    EXPECT_EQ(config.ca_file, "/env/path/ca.pem");
}
