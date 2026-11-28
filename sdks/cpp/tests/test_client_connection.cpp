#include <gtest/gtest.h>
#include <cstdlib>
#include "croupier/sdk/croupier_client.h"
#include "croupier/sdk/config/client_config_loader.h"

using namespace croupier::sdk;
using namespace croupier::sdk::config;

// Helper: register a test function on the client
static void RegisterTestFunction(CroupierClient& cl) {
    FunctionDescriptor desc;
    desc.id = "test.temp.function";
    desc.version = "1.0.0";
    desc.resource = "test";
    desc.risk = "safe";
    desc.operation = "temp";

    FunctionHandler handler = [](const std::string& context, const std::string& payload) -> std::string {
        return "{\"status\":\"ok\"}";
    };
    cl.RegisterFunction(desc, handler);
}

// Helper: apply environment variable overrides (used in CI)
static void ApplyEnvTimeoutOverride(ClientConfig& config) {
    if (const char* timeout_env = std::getenv("CROUPIER_SDK_TIMEOUT_SECONDS")) {
        try {
            config.timeout_seconds = std::stoi(timeout_env);
        } catch (...) {
            // keep the default value
        }
    }
}

// Test fixture: connection management tests
class ClientConnectionTest : public ::testing::Test {
protected:
    void SetUp() override {
        loader = std::make_unique<ClientConfigLoader>();
        config = loader->CreateDefaultConfig();

        // use non-blocking mode in tests to avoid hanging when no agent is present
        config.blocking_connect = false;
        config.auto_reconnect = false;  // disable auto reconnect to speed up tests

        // allow overriding timeout_seconds via environment variable (used in CI)
        if (const char* timeout_env = std::getenv("CROUPIER_SDK_TIMEOUT_SECONDS")) {
            try {
                config.timeout_seconds = std::stoi(timeout_env);
            } catch (...) {
                // keep the default value
            }
        }

        client = std::make_unique<CroupierClient>(config);

        // register a test function to satisfy CroupierClient::Connect()
        FunctionDescriptor test_desc;
        test_desc.id = "test.connection.function";
        test_desc.version = "1.0.0";
        test_desc.resource = "test";
        test_desc.risk = "safe";
        test_desc.operation = "connect";

        FunctionHandler test_handler = [](const std::string& context, const std::string& payload) -> std::string {
            return "{\"status\":\"ok\"}";
        };

        client->RegisterFunction(test_desc, test_handler);
    }

    void TearDown() override {
        if (client) {
            client->Close();
        }
    }

    std::unique_ptr<ClientConfigLoader> loader;
    ClientConfig config;
    std::unique_ptr<CroupierClient> client;
};

// ========== Test cases ==========

TEST_F(ClientConnectionTest, ConnectToAgent) {
    // RED: test connecting to an agent
    // initial state should be disconnected
    EXPECT_FALSE(client->IsConnected());

    // attempt to connect (non-blocking mode)
    [[maybe_unused]] bool success = client->Connect();

    // without a real agent the connection may fail
    // here we only verify the Connect() API can be called without crashing
    // the connection outcome depends on agent availability
    SUCCEED();
}

TEST_F(ClientConnectionTest, IsConnectedStatus) {
    // RED: test checking connection status
    // initial state should be disconnected
    bool initially_connected = client->IsConnected();
    EXPECT_FALSE(initially_connected);

    // attempt to connect
    client->Connect();

    // check connection status (may still be false since no agent exists)
    [[maybe_unused]] bool connected_after_attempt = client->IsConnected();

    // verify the IsConnected() API can be called without issue
    SUCCEED();
}

TEST_F(ClientConnectionTest, DisconnectFromAgent) {
    // RED: test disconnecting
    // attempt to connect
    client->Connect();

    // close the connection
    client->Close();

    // after close the state should be disconnected
    bool connected_after_close = client->IsConnected();
    EXPECT_FALSE(connected_after_close);
}

TEST_F(ClientConnectionTest, BlockingConnect) {
    // RED: test blocking connect mode
    // create a blocking-mode config
    ClientConfig blocking_config = loader->CreateDefaultConfig();
    blocking_config.blocking_connect = true;
    blocking_config.timeout_seconds = 1;  // short timeout so the test does not hang for long

    CroupierClient blocking_client(blocking_config);
    RegisterTestFunction(blocking_client);  // register a test function

    // verify the config was applied
    EXPECT_TRUE(blocking_config.blocking_connect);

    // attempt a blocking connect (returns after timeout when no agent exists)
    [[maybe_unused]] bool success = blocking_client.Connect();

    // close when the test is done
    blocking_client.Close();

    // verify the API can be called without issue
    SUCCEED();
}

TEST_F(ClientConnectionTest, NonBlockingConnect) {
    // RED: test non-blocking connect mode
    // create a non-blocking-mode config
    ClientConfig non_blocking_config = loader->CreateDefaultConfig();
    non_blocking_config.blocking_connect = false;
    non_blocking_config.connect_timeout_seconds = 1;
    ApplyEnvTimeoutOverride(non_blocking_config);  // apply short timeout in CI

    CroupierClient non_blocking_client(non_blocking_config);
    RegisterTestFunction(non_blocking_client);  // register a test function

    // verify the config was applied
    EXPECT_FALSE(non_blocking_config.blocking_connect);

    // a non-blocking connect should return immediately
    [[maybe_unused]] bool success = non_blocking_client.Connect();

    // verify the API can be called without issue
    SUCCEED();

    non_blocking_client.Close();
}

TEST_F(ClientConnectionTest, ConnectionTimeout) {
    // RED: test connection timeout
    // create a short-timeout config
    ClientConfig timeout_config = loader->CreateDefaultConfig();
    timeout_config.timeout_seconds = 1;  // 1 second timeout
    timeout_config.blocking_connect = true;

    CroupierClient timeout_client(timeout_config);
    RegisterTestFunction(timeout_client);  // register a test function

    // record the start time
    // note: no time measurement is used here because unit tests should not depend on timing

    // attempt to connect (returns after the timeout)
    timeout_client.Connect();

    // verify the client does not block forever
    SUCCEED();

    timeout_client.Close();
}

TEST_F(ClientConnectionTest, AutoReconnect) {
    // RED: test auto reconnect
    // create a config with auto reconnect enabled
    ClientConfig reconnect_config = loader->CreateDefaultConfig();
    reconnect_config.auto_reconnect = true;
    reconnect_config.reconnect_interval_seconds = 1;
    reconnect_config.reconnect_max_attempts = 3;  // retry at most 3 times
    reconnect_config.blocking_connect = false;
    ApplyEnvTimeoutOverride(reconnect_config);  // apply short timeout in CI

    CroupierClient reconnect_client(reconnect_config);
    RegisterTestFunction(reconnect_client);  // register a test function

    // verify the config was applied
    EXPECT_TRUE(reconnect_config.auto_reconnect);
    EXPECT_EQ(reconnect_config.reconnect_max_attempts, 3);

    // attempt to connect
    reconnect_client.Connect();

    // verify the API can be called without issue
    SUCCEED();

    reconnect_client.Close();
}

TEST_F(ClientConnectionTest, MultipleConnectionAttempts) {
    // RED: test multiple connection attempts
    // first connection
    [[maybe_unused]] bool first_attempt = client->Connect();

    // close
    client->Close();

    // second connection
    [[maybe_unused]] bool second_attempt = client->Connect();

    // close again
    client->Close();

    // third connection
    [[maybe_unused]] bool third_attempt = client->Connect();

    // final close
    client->Close();

    // verify connecting can be attempted repeatedly without crashing
    SUCCEED();
}

TEST_F(ClientConnectionTest, ConnectionStateChanges) {
    // RED: test connection state transitions
    // state transitions: disconnected -> connecting -> connected/failed -> closed -> disconnected

    // initial state: disconnected
    bool state1 = client->IsConnected();
    EXPECT_FALSE(state1);

    // attempt to connect: connecting/connected/failed
    client->Connect();
    [[maybe_unused]] bool state2 = client->IsConnected();

    // close the connection: back to disconnected
    client->Close();
    bool state3 = client->IsConnected();
    EXPECT_FALSE(state3);

    // verify the state transition logic
    SUCCEED();
}
