#include <gtest/gtest.h>
#include "croupier/sdk/croupier_client.h"
#include "croupier/sdk/config/client_config_loader.h"
#include <fstream>

using namespace croupier::sdk;
using namespace croupier::sdk::config;

// Test fixture: client initialization tests
class ClientInitializationTest : public ::testing::Test {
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
    std::string CreateTempFile(const std::string& filename, const std::string& content) {
        std::ofstream file(filename);
        file << content;
        file.close();
        test_files.push_back(filename);
        return filename;
    }

    // Helper: create a default config
    ClientConfig CreateDefaultConfig() {
        return loader->CreateDefaultConfig();
    }

    // Helper: create a custom config
    ClientConfig CreateCustomConfig() {
        ClientConfig config;
        config.game_id = "test-game";
        config.env = "testing";
        config.service_id = "test-service";
        config.agent_addr = "127.0.0.1:19090";
        config.timeout_seconds = 30;
        return config;
    }

    std::unique_ptr<ClientConfigLoader> loader;
    std::vector<std::string> test_files;
};

// ========== Test cases ==========

TEST_F(ClientInitializationTest, InitializeClientDefaultConfig) {
    // RED: initialize the client with the default config
    ClientConfig config = CreateDefaultConfig();

    // Verify the default config was created
    EXPECT_FALSE(config.game_id.empty());
    EXPECT_EQ(config.env, "development");
    EXPECT_EQ(config.agent_addr, "127.0.0.1:19091");

    // Create a client instance (no connect; constructor test only)
    EXPECT_NO_THROW({
        CroupierClient client(config);
    });

    // The client should be created successfully
    CroupierClient client(config);

    // Initial state should be disconnected
    EXPECT_FALSE(client.IsConnected());
}

TEST_F(ClientInitializationTest, InitializeClientCustomConfig) {
    // RED: initialize the client with a custom config
    ClientConfig config = CreateCustomConfig();

    // Verify the custom config
    EXPECT_EQ(config.game_id, "test-game");
    EXPECT_EQ(config.env, "testing");
    EXPECT_EQ(config.service_id, "test-service");

    // Create a client instance
    EXPECT_NO_THROW({
        CroupierClient client(config);
    });

    CroupierClient client(config);

    // Initial state should be disconnected
    EXPECT_FALSE(client.IsConnected());
}

TEST_F(ClientInitializationTest, InitializeClientConfigFile) {
    // RED: initialize the client from a config file
    std::string config_content = R"({
        "game_id": "file-game",
        "env": "development",
        "service_id": "file-service",
        "agent_addr": "127.0.0.1:19090",
        "timeout_seconds": 45
    })";

    std::string config_file = CreateTempFile("test_client_config.json", config_content);

    // Load the config from file
    ClientConfig config = loader->LoadFromFile(config_file);

    // Verify the config loaded correctly
    EXPECT_EQ(config.game_id, "file-game");
    EXPECT_EQ(config.service_id, "file-service");
    EXPECT_EQ(config.timeout_seconds, 45);

    // Create a client instance
    EXPECT_NO_THROW({
        CroupierClient client(config);
    });

    CroupierClient client(config);
    EXPECT_FALSE(client.IsConnected());
}

TEST_F(ClientInitializationTest, InitializeClientMultipleTimesProtection) {
    // RED: test protection against initializing the client multiple times
    ClientConfig config = CreateCustomConfig();

    // Create multiple client instances (each one independent)
    CroupierClient client1(config);
    CroupierClient client2(config);

    // Both clients should be independent instances
    EXPECT_FALSE(client1.IsConnected());
    EXPECT_FALSE(client2.IsConnected());

    // Each client can be managed independently
    // Here we only test that multiple instances do not cause a crash
    SUCCEED();
}

TEST_F(ClientInitializationTest, InitializeClientInvalidConfig) {
    // RED: test that initialization fails with an invalid config
    ClientConfig config;

    // Set an invalid agent address (missing port)
    config.agent_addr = "invalid-address";
    config.game_id = "test-game";

    // Config validation should fail
    std::vector<std::string> errors = loader->ValidateConfig(config);
    EXPECT_FALSE(errors.empty());

    // The client can still be created (validation is deferred to use)
    CroupierClient client(config);

    // But connecting would fail (no actual connect; logic check only)
    // Here we only test that the client can be created
    EXPECT_FALSE(client.IsConnected());
}

TEST_F(ClientInitializationTest, InitializeClientMissingRequiredField) {
    // RED: test a missing required field
    ClientConfig config;

    // game_id is a required field
    config.game_id = "";
    config.env = "development";

    // Load empty JSON
    std::string empty_json = "{}";
    config = loader->LoadFromJson(empty_json);

    // If game_id is empty, validation should fail
    if (config.game_id.empty()) {
        std::vector<std::string> errors = loader->ValidateConfig(config);
        EXPECT_FALSE(errors.empty());
        EXPECT_TRUE(std::any_of(errors.begin(), errors.end(),
            [](const std::string& err) {
                return err.find("game_id") != std::string::npos;
            }));
    } else {
        // If a default game_id is present, validation should pass
        std::vector<std::string> errors = loader->ValidateConfig(config);
        EXPECT_TRUE(errors.empty());
    }

    // The client can be created
    CroupierClient client(config);
    EXPECT_FALSE(client.IsConnected());
}

TEST_F(ClientInitializationTest, GetInitializationState) {
    // RED: test getting the initialization state
    ClientConfig config = CreateCustomConfig();

    // Create a client
    CroupierClient client(config);

    // Initial state should be disconnected
    EXPECT_FALSE(client.IsConnected());

    // Get the local address (may be empty while disconnected)
    EXPECT_FALSE(client.IsConnected());
}

TEST_F(ClientInitializationTest, IsInitializedAfterSuccess) {
    // RED: test the state after successful creation
    ClientConfig config = CreateCustomConfig();

    // Create a client (construction succeeds)
    CroupierClient client(config);

    // Verify the client was initialized correctly
    EXPECT_FALSE(client.IsConnected());

    // The client object exists and is usable
    SUCCEED();
}

TEST_F(ClientInitializationTest, IsInitializedAfterFailure) {
    // RED: test state handling after failure
    ClientConfig config;

    // Use an invalid config
    config.game_id = "";
    config.agent_addr = "";

    // The client can still be created (validation is deferred)
    CroupierClient client(config);

    // State should be disconnected
    EXPECT_FALSE(client.IsConnected());

    // The client object exists but may be in an invalid state
    SUCCEED();
}

TEST_F(ClientInitializationTest, CleanupAfterInitialization) {
    // RED: test cleanup after initialization
    ClientConfig config = CreateCustomConfig();

    {
        // Create a client instance (inner scope)
        CroupierClient client(config);
        EXPECT_FALSE(client.IsConnected());

        // Close explicitly
        client.Close();
    }

    // Leaving scope; the destructor is invoked
    // There should be no memory leak or crash
    SUCCEED();
}

TEST_F(ClientInitializationTest, ReinitializeAfterCleanup) {
    // RED: test re-initialization after cleanup
    ClientConfig config = CreateCustomConfig();

    {
        // First client instance
        CroupierClient client1(config);
        EXPECT_FALSE(client1.IsConnected());
        client1.Close();
    }

    {
        // Second client instance (re-initialization)
        CroupierClient client2(config);
        EXPECT_FALSE(client2.IsConnected());
        client2.Close();
    }

    // Both instances should be created and destroyed cleanly
    SUCCEED();
}
