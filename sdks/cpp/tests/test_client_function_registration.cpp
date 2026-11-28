#include <gtest/gtest.h>
#include "croupier/sdk/croupier_client.h"
#include "croupier/sdk/config/client_config_loader.h"

using namespace croupier::sdk;
using namespace croupier::sdk::config;

// Test fixture: function registration tests
class ClientFunctionRegistrationTest : public ::testing::Test {
protected:
    void SetUp() override {
        loader = std::make_unique<ClientConfigLoader>();
        config = loader->CreateDefaultConfig();
        client = std::make_unique<CroupierClient>(config);
    }

    void TearDown() override {
        // Clean up
    }

    // Helper: create a basic function descriptor
    FunctionDescriptor CreateBasicFunctionDescriptor(const std::string& id) {
        FunctionDescriptor desc;
        desc.id = id;
        desc.version = "1.0.0";
        desc.resource = "player";
        desc.risk = "safe";
        desc.operation = "create";
        desc.enabled = true;
        return desc;
    }

    // Helper: create a simple function handler
    FunctionHandler CreateSimpleHandler(const std::string& response) {
        return [response](const std::string& context, const std::string& payload) -> std::string {
            return response;
        };
    }

    std::unique_ptr<ClientConfigLoader> loader;
    ClientConfig config;
    std::unique_ptr<CroupierClient> client;
};

// ========== Test cases ==========

TEST_F(ClientFunctionRegistrationTest, RegisterSingleFunction) {
    // RED: test registering a single function
    FunctionDescriptor desc = CreateBasicFunctionDescriptor("test.function");

    // Create the function handler
    FunctionHandler handler = CreateSimpleHandler("{\"result\":\"success\"}");

    // Register the function
    bool success = client->RegisterFunction(desc, handler);

    // Registration should succeed
    EXPECT_TRUE(success);
}

TEST_F(ClientFunctionRegistrationTest, RegisterMultipleFunctions) {
    // RED: test registering multiple different functions
    // Create the first function
    FunctionDescriptor func1 = CreateBasicFunctionDescriptor("test.function1");
    FunctionHandler handler1 = CreateSimpleHandler("{\"result\":\"function1\"}");

    bool success1 = client->RegisterFunction(func1, handler1);
    EXPECT_TRUE(success1);

    // Create the second function
    FunctionDescriptor func2 = CreateBasicFunctionDescriptor("test.function2");
    FunctionHandler handler2 = CreateSimpleHandler("{\"result\":\"function2\"}");

    bool success2 = client->RegisterFunction(func2, handler2);
    EXPECT_TRUE(success2);

    // Create the third function
    FunctionDescriptor func3 = CreateBasicFunctionDescriptor("test.function3");
    FunctionHandler handler3 = CreateSimpleHandler("{\"result\":\"function3\"}");

    bool success3 = client->RegisterFunction(func3, handler3);
    EXPECT_TRUE(success3);

    // All functions should register successfully
    EXPECT_TRUE(success1 && success2 && success3);
}

TEST_F(ClientFunctionRegistrationTest, FunctionDescriptorValidation) {
    // RED: test function descriptor validation
    FunctionDescriptor desc = CreateBasicFunctionDescriptor("validated.function");

    // Verify all required fields are set
    EXPECT_FALSE(desc.id.empty());
    EXPECT_FALSE(desc.version.empty());
    EXPECT_FALSE(desc.resource.empty());
    EXPECT_FALSE(desc.risk.empty());
    EXPECT_FALSE(desc.operation.empty());

    // Verify field values
    EXPECT_EQ(desc.id, "validated.function");
    EXPECT_EQ(desc.version, "1.0.0");
    EXPECT_EQ(desc.resource, "player");
    EXPECT_EQ(desc.risk, "safe");
    EXPECT_EQ(desc.operation, "create");
    EXPECT_TRUE(desc.enabled);

    // Registration should succeed
    FunctionHandler handler = CreateSimpleHandler("{\"result\":\"ok\"}");
    bool success = client->RegisterFunction(desc, handler);
    EXPECT_TRUE(success);
}

TEST_F(ClientFunctionRegistrationTest, FunctionHandlerInvocation) {
    // RED: test function handler invocation
    FunctionDescriptor desc = CreateBasicFunctionDescriptor("invokable.function");

    // Create a handler whose effects can be verified
    std::string received_context;
    std::string received_payload;
    bool handler_called = false;

    FunctionHandler handler = [&received_context, &received_payload, &handler_called](
        const std::string& context,
        const std::string& payload) -> std::string {
        received_context = context;
        received_payload = payload;
        handler_called = true;
        return "{\"result\":\"handler_executed\"}";
    };

    // Register the function
    bool success = client->RegisterFunction(desc, handler);
    EXPECT_TRUE(success);

    // Note: here we only test that a handler can be created and registered;
    // actual invocation requires a connection to the agent and is covered in the connection tests
    SUCCEED();
}

TEST_F(ClientFunctionRegistrationTest, RegisterDuplicateFunction) {
    // RED: test registering the same function ID (override behavior)
    FunctionDescriptor func1 = CreateBasicFunctionDescriptor("duplicate.function");
    func1.version = "1.0.0";
    FunctionHandler handler1 = CreateSimpleHandler("{\"version\":\"1.0.0\"}");

    // First registration
    bool success1 = client->RegisterFunction(func1, handler1);
    EXPECT_TRUE(success1);

    // Register a second version with the same ID (should override)
    FunctionDescriptor func2 = CreateBasicFunctionDescriptor("duplicate.function");
    func2.version = "2.0.0";
    FunctionHandler handler2 = CreateSimpleHandler("{\"version\":\"2.0.0\"}");

    bool success2 = client->RegisterFunction(func2, handler2);
    EXPECT_TRUE(success2);

    // The second registration should also succeed (override or update)
    SUCCEED();
}

TEST_F(ClientFunctionRegistrationTest, RegisterInvalidFunctionMissingFields) {
    // RED: test an invalid function (missing required fields)
    FunctionDescriptor desc;

    // Do not set id (a required field)
    desc.id = "";
    desc.version = "1.0.0";
    desc.resource = "test";

    FunctionHandler handler = CreateSimpleHandler("{\"result\":\"test\"}");

    // Registration may fail or be rejected
    bool success = client->RegisterFunction(desc, handler);

    // Expect registration to fail or be rejected;
    // the exact behavior depends on the implementation, here we only verify no crash
    if (desc.id.empty()) {
        // An empty ID should return false
        EXPECT_FALSE(success);
    }
}

TEST_F(ClientFunctionRegistrationTest, FunctionEnabledDisabled) {
    // RED: test function enabled/disabled state
    // Create an enabled function
    FunctionDescriptor enabled_func = CreateBasicFunctionDescriptor("enabled.function");
    enabled_func.enabled = true;
    FunctionHandler handler1 = CreateSimpleHandler("{\"status\":\"enabled\"}");

    bool success1 = client->RegisterFunction(enabled_func, handler1);
    EXPECT_TRUE(success1);
    EXPECT_TRUE(enabled_func.enabled);

    // Create a disabled function
    FunctionDescriptor disabled_func = CreateBasicFunctionDescriptor("disabled.function");
    disabled_func.enabled = false;
    FunctionHandler handler2 = CreateSimpleHandler("{\"status\":\"disabled\"}");

    bool success2 = client->RegisterFunction(disabled_func, handler2);
    EXPECT_TRUE(success2);
    EXPECT_FALSE(disabled_func.enabled);

    // Both functions should register successfully
    EXPECT_TRUE(success1 && success2);
}

TEST_F(ClientFunctionRegistrationTest, FunctionMetadataCompleteness) {
    // RED: test function metadata completeness
    FunctionDescriptor desc;
    desc.id = "complete.function";
    desc.version = "1.2.3";
    desc.resource = "item";
    desc.risk = "warning";
    desc.operation = "grant";
    desc.enabled = true;

    // Verify all metadata fields
    EXPECT_EQ(desc.id, "complete.function");
    EXPECT_EQ(desc.version, "1.2.3");
    EXPECT_EQ(desc.resource, "item");
    EXPECT_EQ(desc.risk, "warning");
    EXPECT_EQ(desc.operation, "grant");
    EXPECT_TRUE(desc.enabled);

    // Verify the risk level is valid
    bool valid_risk = (desc.risk == "safe" || desc.risk == "warning" || desc.risk == "high" || desc.risk == "danger");
    EXPECT_TRUE(valid_risk);

    // Register the function
    FunctionHandler handler = CreateSimpleHandler("{\"metadata\":\"complete\"}");
    bool success = client->RegisterFunction(desc, handler);
    EXPECT_TRUE(success);
}
