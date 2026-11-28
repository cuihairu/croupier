#include <gtest/gtest.h>
#include "croupier/sdk/config/client_config_loader.h"
#include "croupier/sdk/croupier_client.h"

using namespace croupier::sdk;
using namespace croupier::sdk::config;

// Test fixture: default config tests
class ConfigDefaultsTest : public ::testing::Test {
protected:
    void SetUp() override {
        loader = std::make_unique<ClientConfigLoader>();
    }

    void TearDown() override {
        // Cleanup
    }

    std::unique_ptr<ClientConfigLoader> loader;
};

// ========== Test cases ==========

TEST_F(ConfigDefaultsTest, CreateDefaultConfig) {
    // RED: test creating a default config object
    ClientConfig config = loader->CreateDefaultConfig();

    // Verify the config object was created successfully
    EXPECT_FALSE(config.game_id.empty());
    EXPECT_FALSE(config.env.empty());
}

TEST_F(ConfigDefaultsTest, DefaultConfigValues) {
    // RED: test default values of all fields
    ClientConfig config = loader->CreateDefaultConfig();

    // Basic field defaults
    EXPECT_EQ(config.env, "development");
    EXPECT_TRUE(config.insecure);

    // Network defaults
    EXPECT_EQ(config.agent_addr, "127.0.0.1:19091");
    EXPECT_EQ(config.timeout_seconds, 30);
    EXPECT_EQ(config.heartbeat_interval, 60);

    // Reconnect defaults
    EXPECT_TRUE(config.auto_reconnect);
    EXPECT_EQ(config.reconnect_interval_seconds, 5);
    EXPECT_EQ(config.reconnect_max_attempts, 0);  // 0 means unlimited retries

    // Provider info defaults
    EXPECT_EQ(config.provider_lang, "cpp");
    EXPECT_EQ(config.provider_sdk, "croupier-cpp-sdk");

    // Local listen address default
}

TEST_F(ConfigDefaultsTest, DefaultConfigWithRequiredFields) {
    // RED: test required-field validation - game_id is required
    ClientConfig config = loader->CreateDefaultConfig();

    // The default config should have a game_id
    EXPECT_FALSE(config.game_id.empty());

    // Validate the config
    std::vector<std::string> errors = loader->ValidateConfig(config);

    // The default config should be valid
    EXPECT_TRUE(errors.empty()) << "Default config should be valid, but got errors: "
                                << (errors.empty() ? "" : errors[0]);
}

TEST_F(ConfigDefaultsTest, DefaultConfigOptionalFields) {
    // RED: test default values of optional fields
    ClientConfig config = loader->CreateDefaultConfig();

    // Optional fields should have reasonable defaults
    EXPECT_FALSE(config.service_id.empty());  // service_id has a default value
    EXPECT_FALSE(config.provider_lang.empty());
    EXPECT_FALSE(config.provider_sdk.empty());

    // headers defaults to empty
    EXPECT_TRUE(config.headers.empty());

    // auth token defaults to empty
    EXPECT_TRUE(config.auth_token.empty());

    // TLS files default to empty (development mode)
    EXPECT_TRUE(config.cert_file.empty());
    EXPECT_TRUE(config.key_file.empty());
    EXPECT_TRUE(config.ca_file.empty());
    EXPECT_TRUE(config.server_name.empty());
}

TEST_F(ConfigDefaultsTest, DefaultConfigNetworkingDefaults) {
    // RED: test network config defaults
    ClientConfig config = loader->CreateDefaultConfig();

    // Agent address
    EXPECT_EQ(config.agent_addr, "127.0.0.1:19091");

    // Timeout
    EXPECT_EQ(config.timeout_seconds, 30);
    EXPECT_GT(config.timeout_seconds, 0);

    // Heartbeat interval
    EXPECT_EQ(config.heartbeat_interval, 60);
    EXPECT_GT(config.heartbeat_interval, 0);

    // Local listen address
}

TEST_F(ConfigDefaultsTest, DefaultConfigSecurityDefaults) {
    // RED: test security config defaults
    ClientConfig config = loader->CreateDefaultConfig();

    // TLS is off by default in development
    EXPECT_TRUE(config.insecure);

    // TLS files default to empty
    EXPECT_TRUE(config.cert_file.empty());
    EXPECT_TRUE(config.key_file.empty());
    EXPECT_TRUE(config.ca_file.empty());
    EXPECT_TRUE(config.server_name.empty());

    // auth token defaults to empty
    EXPECT_TRUE(config.auth_token.empty());

    // Verify the development config should be valid
    std::vector<std::string> errors = loader->ValidateConfig(config);
    EXPECT_TRUE(errors.empty());
}

TEST_F(ConfigDefaultsTest, DefaultConfigReconnectDefaults) {
    // RED: test reconnect config defaults
    ClientConfig config = loader->CreateDefaultConfig();

    // auto reconnect is on by default
    EXPECT_TRUE(config.auto_reconnect);

    // reconnect interval
    EXPECT_EQ(config.reconnect_interval_seconds, 5);
    EXPECT_GT(config.reconnect_interval_seconds, 0);

    // max reconnect attempts (0 means unlimited retries)
    EXPECT_EQ(config.reconnect_max_attempts, 0);
}

TEST_F(ConfigDefaultsTest, DefaultConfigEmptyToDefault) {
    // RED: test that an empty config uses defaults
    std::string empty_json = "{}";

    ClientConfig config = loader->LoadFromJson(empty_json);

    // Defaults should be filled in
    EXPECT_EQ(config.env, "development");
    EXPECT_TRUE(config.insecure);
    EXPECT_EQ(config.provider_lang, "cpp");
    EXPECT_EQ(config.provider_sdk, "croupier-cpp-sdk");

    // game_id should have a default value (possibly a generated ID)
    EXPECT_FALSE(config.game_id.empty());
}

TEST_F(ConfigDefaultsTest, DefaultConfigPartialFields) {
    // RED: test that partial fields use defaults
    std::string partial_json = R"({
        "game_id": "test-game",
        "timeout_seconds": 90
    })";

    ClientConfig config = loader->LoadFromJson(partial_json);

    // Explicitly set fields
    EXPECT_EQ(config.game_id, "test-game");
    EXPECT_EQ(config.timeout_seconds, 90);

    // Other fields should use defaults
    EXPECT_EQ(config.env, "development");
    EXPECT_TRUE(config.insecure);
    EXPECT_EQ(config.agent_addr, "127.0.0.1:19091");
    EXPECT_EQ(config.provider_lang, "cpp");

    // Reconnect defaults
    EXPECT_TRUE(config.auto_reconnect);
    EXPECT_EQ(config.reconnect_interval_seconds, 5);
    EXPECT_EQ(config.reconnect_max_attempts, 0);
}

TEST_F(ConfigDefaultsTest, ValidateConfigMissingRequiredField) {
    // RED: test validation of a missing required field
    std::string invalid_json = R"({
        "env": "development"
    })";  // missing game_id

    ClientConfig config = loader->LoadFromJson(invalid_json);

    // Loading should succeed (game_id may have a default)
    // But if game_id is empty, validation should fail
    if (config.game_id.empty()) {
        std::vector<std::string> errors = loader->ValidateConfig(config);
        EXPECT_FALSE(errors.empty());
        EXPECT_TRUE(std::any_of(errors.begin(), errors.end(),
            [](const std::string& err) {
                return err.find("game_id") != std::string::npos &&
                       (err.find("required") != std::string::npos ||
                        err.find("must not be empty") != std::string::npos);
            }));
    } else {
        // If a default game_id is present, validation should pass
        std::vector<std::string> errors = loader->ValidateConfig(config);
        EXPECT_TRUE(errors.empty());
    }
}
