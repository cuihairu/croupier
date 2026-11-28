#include <gtest/gtest.h>
#include "croupier/sdk/config/client_config_loader.h"
#include "croupier/sdk/croupier_client.h"
#include <fstream>
#include <cstdio>

using namespace croupier::sdk;
using namespace croupier::sdk::config;

// Test fixture: Config Loading Tests
class ConfigLoadingTest : public ::testing::Test {
protected:
    void SetUp() override {
        loader = std::make_unique<ClientConfigLoader>();
    }

    void TearDown() override {
        // Clean up test files
        for (const auto& file : test_files) {
            std::remove(file.c_str());
        }
        test_files.clear();
    }

    // Helper: create a temporary test file
    std::string CreateTempFile(const std::string& content) {
        std::string filename = "test_config_" + std::to_string(test_files.size()) + ".json";
        std::ofstream file(filename);
        file << content;
        file.close();
        test_files.push_back(filename);
        return filename;
    }

    std::unique_ptr<ClientConfigLoader> loader;
    std::vector<std::string> test_files;
};

// ========== Test cases ==========

TEST_F(ConfigLoadingTest, LoadFromFileValid) {
    // RED: test loading a valid config file
    std::string valid_config = R"({
        "game_id": "test-game",
        "env": "development",
        "service_id": "test-service",
        "agent_addr": "127.0.0.1:19090"
    })";

    std::string config_file = CreateTempFile(valid_config);

    // Loading should succeed without throwing
    EXPECT_NO_THROW({
        ClientConfig config = loader->LoadFromFile(config_file);
        EXPECT_EQ(config.game_id, "test-game");
        EXPECT_EQ(config.env, "development");
        EXPECT_EQ(config.service_id, "test-service");
        EXPECT_EQ(config.agent_addr, "127.0.0.1:19090");
    });
}

TEST_F(ConfigLoadingTest, LoadFromFileNotFound) {
    // RED: test the case where the file does not exist
    std::string non_existent_file = "non_existent_config_12345.json";

    // Should throw an exception
    EXPECT_THROW({
        loader->LoadFromFile(non_existent_file);
    }, std::runtime_error);
}

TEST_F(ConfigLoadingTest, LoadFromFileInvalidJson) {
    // RED: test invalid JSON format
    std::string invalid_json = "{ this is not valid json }";
    std::string config_file = CreateTempFile(invalid_json);

    // Should throw an exception
    EXPECT_THROW({
        loader->LoadFromFile(config_file);
    }, std::runtime_error);
}

TEST_F(ConfigLoadingTest, LoadFromFileEmptyJson) {
    // RED: test an empty JSON object
    std::string empty_json = "{}";
    std::string config_file = CreateTempFile(empty_json);

    // Loading should succeed (using default values)
    EXPECT_NO_THROW({
        ClientConfig config = loader->LoadFromFile(config_file);
        // Verify default values
        EXPECT_EQ(config.agent_addr, "127.0.0.1:19091");
        EXPECT_EQ(config.service_id, "cpp-service");
        EXPECT_EQ(config.env, "development");
    });
}

TEST_F(ConfigLoadingTest, LoadFromFilePartialConfig) {
    // RED: test a partial config
    std::string partial_config = R"({
        "game_id": "partial-game",
        "env": "staging"
    })";

    std::string config_file = CreateTempFile(partial_config);

    EXPECT_NO_THROW({
        ClientConfig config = loader->LoadFromFile(config_file);
        EXPECT_EQ(config.game_id, "partial-game");
        EXPECT_EQ(config.env, "staging");
        // Other fields should use defaults
        EXPECT_EQ(config.service_id, "cpp-service");
    });
}

TEST_F(ConfigLoadingTest, LoadFromJsonStringValid) {
    // RED: test loading from a JSON string
    std::string json_content = R"({
        "game_id": "json-game",
        "service_id": "json-service",
        "agent_addr": "192.168.1.1:8080"
    })";

    EXPECT_NO_THROW({
        ClientConfig config = loader->LoadFromJson(json_content);
        EXPECT_EQ(config.game_id, "json-game");
        EXPECT_EQ(config.service_id, "json-service");
        EXPECT_EQ(config.agent_addr, "192.168.1.1:8080");
    });
}

TEST_F(ConfigLoadingTest, LoadFromJsonStringInvalid) {
    // RED: test an invalid JSON string
    std::string invalid_json = "{ invalid }";

    EXPECT_THROW({
        loader->LoadFromJson(invalid_json);
    }, std::runtime_error);
}
