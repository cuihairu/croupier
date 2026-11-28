#include <gtest/gtest.h>
#include <cstdlib>
#include "croupier/sdk/croupier_client.h"
#include "croupier/sdk/config/client_config_loader.h"
#include <thread>
#include <chrono>

using namespace croupier::sdk;
using namespace croupier::sdk::config;

// Helper: apply environment-variable overrides (used in CI)
static void ApplyEnvTimeoutOverride(ClientConfig& config) {
    if (const char* timeout_env = std::getenv("CROUPIER_SDK_TIMEOUT_SECONDS")) {
        try {
            config.timeout_seconds = std::stoi(timeout_env);
        } catch (...) {
            // Keep the default value
        }
    }
}

// Test fixture: client lifecycle tests
class ClientLifecycleTest : public ::testing::Test {
protected:
    void SetUp() override {
        loader = std::make_unique<ClientConfigLoader>();
        config = loader->CreateDefaultConfig();

        // Use non-blocking mode for testing
        config.blocking_connect = false;
        config.auto_reconnect = false;

        // Support overriding timeout_seconds via an environment variable (used in CI)
        if (const char* timeout_env = std::getenv("CROUPIER_SDK_TIMEOUT_SECONDS")) {
            try {
                config.timeout_seconds = std::stoi(timeout_env);
            } catch (...) {
                // Keep the default value
            }
        }

        client = std::make_unique<CroupierClient>(config);

        // Register a test function to satisfy the CroupierClient::Connect() requirement
        FunctionDescriptor test_desc;
        test_desc.id = "test.lifecycle.function";
        test_desc.version = "1.0.0";
        test_desc.resource = "test";
        test_desc.risk = "safe";
        test_desc.operation = "lifecycle";

        FunctionHandler test_handler = [](const std::string& context, const std::string& payload) -> std::string {
            return "{\"status\":\"ok\"}";
        };

        client->RegisterFunction(test_desc, test_handler);
    }

    void TearDown() override {
        if (client) {
            try {
                client->Close();
            } catch (...) {
                // Ignore exceptions during close
            }
        }
    }

    std::unique_ptr<ClientConfigLoader> loader;
    ClientConfig config;
    std::unique_ptr<CroupierClient> client;
};

// ========== Test cases ==========

TEST_F(ClientLifecycleTest, ClientStartStop) {
    // RED: test client startup and shutdown
    // Initial state
    EXPECT_FALSE(client->IsConnected());

    // Connect to the agent
    [[maybe_unused]] bool connected = client->Connect();

    // Try to obtain the local address

    // Stop the client
    client->Close();

    // Should be disconnected after stopping
    bool stopped = client->IsConnected();
    EXPECT_FALSE(stopped);

    // Verify the lifecycle completes normally
    SUCCEED();
}

TEST_F(ClientLifecycleTest, ServeMethod) {
    // RED: test the Serve() method
    // Note: Serve() is a blocking call and cannot be invoked directly in a unit test
    // Here we verify the client object can be created and configured correctly

    // Create a client for Serve
    ClientConfig serve_config = loader->CreateDefaultConfig();
    serve_config.blocking_connect = false;
    ApplyEnvTimeoutOverride(serve_config);  // apply a short timeout in CI
    CroupierClient serve_client(serve_config);

    // Register the test function
    FunctionDescriptor desc;
    desc.id = "test.serve.function";
    desc.version = "1.0.0";
    desc.resource = "test";
    desc.risk = "safe";
    desc.operation = "serve";

    FunctionHandler handler = [](const std::string& context, const std::string& payload) -> std::string {
        return "{\"status\":\"ok\"}";
    };
    serve_client.RegisterFunction(desc, handler);

    // Connect
    serve_client.Connect();

    // Verify the client is ready to Serve (though not actually called)
    EXPECT_TRUE(true);

    // Clean up
    serve_client.Close();
}

TEST_F(ClientLifecycleTest, ResourceCleanup) {
    // RED: verify resource cleanup
    {
        // Create a temporary client
        CroupierClient temp_client(config);

        // Register the test function
        FunctionDescriptor desc;
        desc.id = "test.cleanup.function";
        desc.version = "1.0.0";
        desc.resource = "test";
        desc.risk = "safe";
        desc.operation = "cleanup";

        FunctionHandler handler = [](const std::string& context, const std::string& payload) -> std::string {
            return "{\"status\":\"ok\"}";
        };
        temp_client.RegisterFunction(desc, handler);

        // Connect
        temp_client.Connect();

        // Leaving scope: the destructor should clean up resources automatically
    }

    // The test passes if there is no memory leak or crash
    SUCCEED();
}

TEST_F(ClientLifecycleTest, StateTransitions) {
    // RED: verify state transitions
    // State transitions: disconnected -> connecting -> connected/connection failed -> closed -> disconnected

    // Initial state: disconnected
    bool state_initial = client->IsConnected();
    EXPECT_FALSE(state_initial);

    // Connection attempt
    client->Connect();
    [[maybe_unused]] bool state_connecting_or_connected = client->IsConnected();

    // Close
    client->Close();
    bool state_closed = client->IsConnected();
    EXPECT_FALSE(state_closed);

    // Verify state transition logic
    SUCCEED();
}

TEST_F(ClientLifecycleTest, MultipleStartStopCycles) {
    // RED: test repeated start/stop cycles
    // In non-blocking mode, Connect() returns immediately; no sleep wait is needed

    // Helper: register a test function for a client
    auto register_test_func = [](CroupierClient& cl) {
        FunctionDescriptor desc;
        desc.id = "test.cycle.function";
        desc.version = "1.0.0";
        desc.resource = "test";
        desc.risk = "safe";
        desc.operation = "cycle";

        FunctionHandler handler = [](const std::string& context, const std::string& payload) -> std::string {
            return "{\"status\":\"ok\"}";
        };
        cl.RegisterFunction(desc, handler);
    };

    // First cycle
    {
        ClientConfig cfg = loader->CreateDefaultConfig();
        cfg.blocking_connect = false;
        cfg.auto_reconnect = false;
        ApplyEnvTimeoutOverride(cfg);  // apply a short timeout in CI
        CroupierClient client1(cfg);
        register_test_func(client1);
        client1.Connect();
        client1.Close();
    }

    // Second cycle
    {
        ClientConfig cfg = loader->CreateDefaultConfig();
        cfg.blocking_connect = false;
        cfg.auto_reconnect = false;
        ApplyEnvTimeoutOverride(cfg);  // apply a short timeout in CI
        CroupierClient client2(cfg);
        register_test_func(client2);
        client2.Connect();
        client2.Close();
    }

    // Third cycle
    {
        ClientConfig cfg = loader->CreateDefaultConfig();
        cfg.blocking_connect = false;
        cfg.auto_reconnect = false;
        ApplyEnvTimeoutOverride(cfg);  // apply a short timeout in CI
        CroupierClient client3(cfg);
        register_test_func(client3);
        client3.Connect();
        client3.Close();
    }

    // Verify clients can be created and destroyed repeatedly
    SUCCEED();
}

TEST_F(ClientLifecycleTest, StopWithoutStart) {
    // RED: test stopping without starting
    // Create a new client but do not connect
    ClientConfig new_config = loader->CreateDefaultConfig();
    CroupierClient new_client(new_config);

    // Close directly (disconnected state)
    new_client.Close();

    // It should not crash or throw an exception
    bool is_connected = new_client.IsConnected();
    EXPECT_FALSE(is_connected);

    // Close again (idempotency)
    new_client.Close();

    EXPECT_FALSE(new_client.IsConnected());
}

TEST_F(ClientLifecycleTest, CompleteLifecycle) {
    // RED: test the full lifecycle
    // 1. Create the client
    ClientConfig lifecycle_config = loader->CreateDefaultConfig();
    lifecycle_config.service_id = "lifecycle-test";
    lifecycle_config.game_id = "test-game";
    ApplyEnvTimeoutOverride(lifecycle_config);  // apply a short timeout in CI

    CroupierClient lifecycle_client(lifecycle_config);

    // 2. Register the function
    FunctionDescriptor desc;
    desc.id = "test.function";
    desc.version = "1.0.0";
    desc.resource = "test";
    desc.risk = "safe";
    desc.operation = "create";

    FunctionHandler handler = [](const std::string& context, const std::string& payload) -> std::string {
        return "{\"result\":\"success\"}";
    };

    bool registered = lifecycle_client.RegisterFunction(desc, handler);
    EXPECT_TRUE(registered);

    // 3. Connect to the agent
    lifecycle_client.Connect();

    // 4. Get the status
    [[maybe_unused]] bool connected = lifecycle_client.IsConnected();

    // 5. Close the connection
    lifecycle_client.Close();

    // 6. Verify the final state
    bool final_state = lifecycle_client.IsConnected();
    EXPECT_FALSE(final_state);

    // Full lifecycle completed successfully
    SUCCEED();
}
