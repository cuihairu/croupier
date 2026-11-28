#include <gtest/gtest.h>
#include "croupier/sdk/croupier_client.h"
#include <algorithm>
#include <sstream>
#include <random>

using namespace croupier::sdk;

// Utility function test class
class UtilsTest : public ::testing::Test {
protected:
    void SetUp() override {
        // Initialize the test environment
    }

    void TearDown() override {
        // Clean up the test environment
    }
};

// Test config validation
TEST_F(UtilsTest, ClientConfigValidation) {
    // Test a valid config
    {
        ClientConfig valid_config;
        valid_config.game_id = "test-game";
        valid_config.env = "development";
        valid_config.service_id = "test-service";
        valid_config.agent_addr = "127.0.0.1:19090";

        // Creating the client should succeed
        EXPECT_NO_THROW({
            CroupierClient client(valid_config);
        });
    }

    // Test an empty game_id
    {
        ClientConfig invalid_config;
        invalid_config.game_id = "";  // empty game_id
        invalid_config.env = "development";
        invalid_config.service_id = "test-service";

        // Should still be creatable, with a warning
        EXPECT_NO_THROW({
            CroupierClient client(invalid_config);
        });
    }

    // Test an invalid environment
    {
        ClientConfig config;
        config.game_id = "test-game";
        config.env = "invalid-environment";  // invalid environment
        config.service_id = "test-service";

        // Should still be creatable, with a warning
        EXPECT_NO_THROW({
            CroupierClient client(config);
        });
    }
}

// Test InvokeOptions creation and validation
TEST_F(UtilsTest, InvokeOptionsCreation) {
    InvokeOptions options;
    options.idempotency_key = "test-key-123";
    options.route = "lb";
    options.target_service_id = "target-service";
    options.hash_key = "hash-123";
    options.trace_id = "trace-456";
    options.metadata["user_id"] = "user123";
    options.metadata["session_id"] = "session456";

    EXPECT_EQ(options.idempotency_key, "test-key-123");
    EXPECT_EQ(options.route, "lb");
    EXPECT_EQ(options.target_service_id, "target-service");
    EXPECT_EQ(options.hash_key, "hash-123");
    EXPECT_EQ(options.trace_id, "trace-456");
    EXPECT_EQ(options.metadata.size(), 2U);
    EXPECT_EQ(options.metadata["user_id"], "user123");
    EXPECT_EQ(options.metadata["session_id"], "session456");
}

// Test routing strategy validation
TEST_F(UtilsTest, RouteValidation) {
    std::vector<std::string> valid_routes = {"lb", "broadcast", "targeted", "hash"};

    for (const auto& route : valid_routes) {
        InvokeOptions options;
        options.route = route;

        // All of these should be valid routing types
        EXPECT_FALSE(options.route.empty());
        EXPECT_TRUE(route == "lb" || route == "broadcast" || route == "targeted" || route == "hash");
    }
}

// Test the TaskEvent struct
TEST_F(UtilsTest, TaskEventCreation) {
    TaskEvent event;
    event.event_type = "progress";
    event.task_id = "job-123";
    event.payload = R"({"progress": 50, "message": "Processing..."})";
    event.error = "";
    event.done = false;

    EXPECT_EQ(event.event_type, "progress");
    EXPECT_EQ(event.task_id, "job-123");
    EXPECT_FALSE(event.payload.empty());
    EXPECT_TRUE(event.error.empty());
    EXPECT_FALSE(event.done);

    // Test a done event
    TaskEvent done_event;
    done_event.event_type = "done";
    done_event.task_id = "job-123";
    done_event.payload = R"({"result": "success"})";
    done_event.done = true;

    EXPECT_TRUE(done_event.done);
    EXPECT_EQ(done_event.event_type, "done");
}

// Test an error event
TEST_F(UtilsTest, TaskEventError) {
    TaskEvent error_event;
    error_event.event_type = "error";
    error_event.task_id = "job-456";
    error_event.error = "Connection failed";
    error_event.done = true;

    EXPECT_EQ(error_event.event_type, "error");
    EXPECT_FALSE(error_event.error.empty());
    EXPECT_TRUE(error_event.done);
}

// Test FunctionDescriptor creation
TEST_F(UtilsTest, FunctionDescriptorCreation) {
    FunctionDescriptor desc;
    desc.id = "player.ban";
    desc.version = "1.0.0";
    desc.resource = "player";
    desc.operation = "ban";
    desc.risk = "danger";
    desc.enabled = true;
    desc.permission = "player.ban";

    EXPECT_EQ(desc.id, "player.ban");
    EXPECT_EQ(desc.version, "1.0.0");
    EXPECT_EQ(desc.resource, "player");
    EXPECT_EQ(desc.operation, "ban");
    EXPECT_EQ(desc.risk, "danger");
    EXPECT_TRUE(desc.enabled);
    EXPECT_EQ(desc.permission, "player.ban");
}

// Test config boundary conditions
TEST_F(UtilsTest, ConfigurationBoundaryConditions) {
    // Test an overly long string
    ClientConfig config;
    config.game_id = std::string(1000, 'a'); // a 1000-char game_id
    config.env = "development";
    config.service_id = "test";

    // Should handle long strings
    EXPECT_NO_THROW({
        CroupierClient client(config);
    });

    // Test special characters
    ClientConfig special_config;
    special_config.game_id = "test-game-#@$%";
    special_config.env = "development";
    special_config.service_id = "service_123";

    EXPECT_NO_THROW({
        CroupierClient client(special_config);
    });
}

// Test timeout configuration
TEST_F(UtilsTest, TimeoutConfiguration) {
    ClientConfig config;
    config.game_id = "test";
    config.env = "development";
    config.timeout_seconds = 60; // 1-minute timeout

    EXPECT_EQ(config.timeout_seconds, 60);

    // Test extreme values
    config.timeout_seconds = 0; // immediate timeout
    EXPECT_EQ(config.timeout_seconds, 0);

    config.timeout_seconds = 3600; // 1-hour timeout
    EXPECT_EQ(config.timeout_seconds, 3600);
}

// Test authentication configuration
TEST_F(UtilsTest, AuthenticationConfiguration) {
    ClientConfig config;
    config.game_id = "test";
    config.env = "production";
    config.auth_token = "Bearer eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9...";
    config.headers["X-API-Version"] = "v2";
    config.headers["X-Client-Version"] = "1.0.0";

    EXPECT_FALSE(config.auth_token.empty());
    EXPECT_EQ(config.headers.size(), 2U);
    EXPECT_EQ(config.headers["X-API-Version"], "v2");
    EXPECT_EQ(config.headers["X-Client-Version"], "1.0.0");
}

// Test TLS configuration
TEST_F(UtilsTest, TLSConfiguration) {
    ClientConfig config;
    config.game_id = "test";
    config.env = "production";
    config.insecure = false;
    config.cert_file = "/etc/croupier/client.crt";
    config.key_file = "/etc/croupier/client.key";
    config.ca_file = "/etc/croupier/ca.crt";
    config.server_name = "croupier.internal";

    EXPECT_FALSE(config.insecure);
    EXPECT_FALSE(config.cert_file.empty());
    EXPECT_FALSE(config.key_file.empty());
    EXPECT_FALSE(config.ca_file.empty());
    EXPECT_FALSE(config.server_name.empty());
}

// Test idempotency key generation logic
TEST_F(UtilsTest, IdempotencyKeyGeneration) {
    std::string key1 = utils::NewIdempotencyKey();
    std::string key2 = utils::NewIdempotencyKey();

    auto is_hex = [](unsigned char c) {
        return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f');
    };

    EXPECT_NE(key1, key2);
    EXPECT_EQ(key1.size(), 32U);
    EXPECT_EQ(key2.size(), 32U);
    EXPECT_TRUE(std::all_of(key1.begin(), key1.end(), is_hex));
    EXPECT_TRUE(std::all_of(key2.begin(), key2.end(), is_hex));
}
