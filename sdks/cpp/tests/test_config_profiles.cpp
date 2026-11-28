#include <gtest/gtest.h>
#include "croupier/sdk/config/client_config_loader.h"
#include "croupier/sdk/croupier_client.h"
#include <fstream>

using namespace croupier::sdk;
using namespace croupier::sdk::config;

// Fixture: config file and profile tests
class ConfigProfileTest : public ::testing::Test {
protected:
    void SetUp() override {
        loader = std::make_unique<ClientConfigLoader>();
    }

    void TearDown() override {
        // clean up test files
        for (const auto& file : test_files) {
            std::remove(file.c_str());
        }
        test_files.clear();
    }

    // Helper: create a temp test file
    std::string CreateTempFile(const std::string& filename, const std::string& content) {
        std::ofstream file(filename);
        file << content;
        file.close();
        test_files.push_back(filename);
        return filename;
    }

    // Helper: create the base config file
    std::string CreateBaseConfigFile() {
        std::string content = R"({
            "game_id": "base-game",
            "env": "development",
            "service_id": "base-service",
            "agent_addr": "127.0.0.1:19090",
            "insecure": true,
            "timeout_seconds": 30
        })";
        return CreateTempFile("base_config.json", content);
    }

    // Helper: create a profile config file
    std::string CreateProfileConfigFile(const std::string& env) {
        std::string content;
        if (env == "development") {
            content = R"({
                "game_id": "dev-game",
                "env": "development",
                "insecure": true,
                "agent_addr": "localhost:19090"
            })";
        } else if (env == "staging") {
            content = R"({
                "game_id": "staging-game",
                "env": "staging",
                "insecure": false,
                "cert_file": "/path/to/staging/cert.pem",
                "key_file": "/path/to/staging/key.pem",
                "ca_file": "/path/to/staging/ca.pem",
                "server_name": "staging.example.com"
            })";
        } else if (env == "production") {
            content = R"({
                "game_id": "prod-game",
                "env": "production",
                "insecure": false,
                "cert_file": "/path/to/prod/cert.pem",
                "key_file": "/path/to/prod/key.pem",
                "ca_file": "/path/to/prod/ca.pem",
                "server_name": "prod.example.com",
                "auth_token": "Bearer prod-token",
                "timeout_seconds": 60
            })";
        }
        return CreateTempFile("profile_" + env + ".json", content);
    }

    std::unique_ptr<ClientConfigLoader> loader;
    std::vector<std::string> test_files;
};

// ========== Test cases ==========

TEST_F(ConfigProfileTest, LoadProfileDevelopment) {
    // RED: load the development environment profile
    std::string profile_file = CreateProfileConfigFile("development");

    ClientConfig config = loader->LoadFromFile(profile_file);

    EXPECT_EQ(config.game_id, "dev-game");
    EXPECT_EQ(config.env, "development");
    EXPECT_TRUE(config.insecure);
    EXPECT_EQ(config.agent_addr, "localhost:19090");
}

TEST_F(ConfigProfileTest, LoadProfileStaging) {
    // RED: load the staging environment profile
    std::string profile_file = CreateProfileConfigFile("staging");

    ClientConfig config = loader->LoadFromFile(profile_file);

    EXPECT_EQ(config.game_id, "staging-game");
    EXPECT_EQ(config.env, "staging");
    EXPECT_FALSE(config.insecure);
    EXPECT_EQ(config.cert_file, "/path/to/staging/cert.pem");
    EXPECT_EQ(config.key_file, "/path/to/staging/key.pem");
    EXPECT_EQ(config.ca_file, "/path/to/staging/ca.pem");
    EXPECT_EQ(config.server_name, "staging.example.com");
}

TEST_F(ConfigProfileTest, LoadProfileProduction) {
    // RED: load the production environment profile
    std::string profile_file = CreateProfileConfigFile("production");

    ClientConfig config = loader->LoadFromFile(profile_file);

    EXPECT_EQ(config.game_id, "prod-game");
    EXPECT_EQ(config.env, "production");
    EXPECT_FALSE(config.insecure);
    EXPECT_EQ(config.cert_file, "/path/to/prod/cert.pem");
    EXPECT_EQ(config.key_file, "/path/to/prod/key.pem");
    EXPECT_EQ(config.ca_file, "/path/to/prod/ca.pem");
    EXPECT_EQ(config.server_name, "prod.example.com");
    EXPECT_EQ(config.auth_token, "Bearer prod-token");
    EXPECT_EQ(config.timeout_seconds, 60);
}

TEST_F(ConfigProfileTest, LoadProfileWithBaseMerge) {
    // RED: merge base.json + profile.json
    std::string base_file = CreateBaseConfigFile();
    std::string profile_file = CreateProfileConfigFile("staging");

    // load the base config
    ClientConfig base = loader->LoadFromFile(base_file);
    EXPECT_EQ(base.game_id, "base-game");
    EXPECT_EQ(base.env, "development");

    // load the profile config
    ClientConfig profile = loader->LoadFromFile(profile_file);

    // merge configs (profile overrides base)
    ClientConfig merged = loader->MergeConfigs(base, profile);

    // profile values should override base
    EXPECT_EQ(merged.game_id, "staging-game");
    EXPECT_EQ(merged.env, "staging");
    EXPECT_FALSE(merged.insecure);

    // values unique to base should be preserved
    EXPECT_EQ(merged.service_id, "base-service");

    // security settings from the profile should apply
    EXPECT_EQ(merged.cert_file, "/path/to/staging/cert.pem");
    EXPECT_EQ(merged.server_name, "staging.example.com");
}

TEST_F(ConfigProfileTest, LoadProfileCustomPath) {
    // RED: custom config file path
    std::string custom_path = "custom_profile.json";
    std::string content = R"({
        "game_id": "custom-game",
        "env": "custom",
        "agent_addr": "192.168.1.1:8080"
    })";

    CreateTempFile(custom_path, content);

    ClientConfig config = loader->LoadFromFile(custom_path);

    EXPECT_EQ(config.game_id, "custom-game");
    EXPECT_EQ(config.env, "custom");
    EXPECT_EQ(config.agent_addr, "192.168.1.1:8080");
}

TEST_F(ConfigProfileTest, LoadProfileNotFound) {
    // RED: missing profile file raises an exception
    std::string nonexistent_file = "nonexistent_profile.json";

    EXPECT_THROW(
        loader->LoadFromFile(nonexistent_file),
        std::runtime_error
    );
}

TEST_F(ConfigProfileTest, LoadProfileInvalidJson) {
    // RED: invalid JSON format
    std::string invalid_file = "invalid_profile.json";
    std::string invalid_content = R"({
        "game_id": "test-game",
        "env": "development",
        "invalid_json": [
    })";  // missing closing brace

    CreateTempFile(invalid_file, invalid_content);

    EXPECT_THROW(
        loader->LoadFromFile(invalid_file),
        std::runtime_error
    );
}

TEST_F(ConfigProfileTest, LoadProfileOverrideDefaults) {
    // RED: profile overrides default config values
    // first create a config with defaults
    std::string default_content = R"({
        "game_id": "default-game",
        "env": "development",
        "timeout_seconds": 30,
        "auto_reconnect": true,
        "reconnect_interval_seconds": 5,
        "reconnect_max_attempts": 0
    })";
    std::string default_file = CreateTempFile("default_config.json", default_content);

    // load the default config
    ClientConfig default_config = loader->LoadFromFile(default_file);
    EXPECT_EQ(default_config.timeout_seconds, 30);
    EXPECT_TRUE(default_config.auto_reconnect);

    // create a profile config overriding some defaults
    std::string profile_content = R"({
        "game_id": "profile-game",
        "timeout_seconds": 90,
        "auto_reconnect": false,
        "reconnect_max_attempts": 10
    })";
    std::string profile_file = CreateTempFile("override_profile.json", profile_content);

    // load the profile config
    ClientConfig profile_config = loader->LoadFromFile(profile_file);

    // merge configs
    ClientConfig merged = loader->MergeConfigs(default_config, profile_config);

    // verify the profile overrode the defaults
    EXPECT_EQ(merged.game_id, "profile-game");
    EXPECT_EQ(merged.timeout_seconds, 90);  // overridden
    EXPECT_FALSE(merged.auto_reconnect);  // boolean overridden
    EXPECT_EQ(merged.reconnect_interval_seconds, 5);  // default preserved
    EXPECT_EQ(merged.reconnect_max_attempts, 10);  // overridden
}
