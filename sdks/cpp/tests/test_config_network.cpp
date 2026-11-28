#include <gtest/gtest.h>
#include "croupier/sdk/config/client_config_loader.h"
#include "croupier/sdk/croupier_client.h"

using namespace croupier::sdk;
using namespace croupier::sdk::config;

// Test fixture: network address validation tests
class ConfigNetworkTest : public ::testing::Test {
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

TEST_F(ConfigNetworkTest, ValidAgentAddress) {
    // RED: test a valid Agent address - IPv4
    std::string valid_config = R"({
        "game_id": "test-game",
        "agent_addr": "127.0.0.1:19090"
    })";

    EXPECT_NO_THROW({
        ClientConfig config = loader->LoadFromJson(valid_config);
        EXPECT_EQ(config.agent_addr, "127.0.0.1:19090");
    });
}

TEST_F(ConfigNetworkTest, ValidAgentAddressWithHostname) {
    // RED: test a valid Agent address - hostname
    std::string valid_config = R"({
        "game_id": "test-game",
        "agent_addr": "localhost:19090"
    })";

    EXPECT_NO_THROW({
        ClientConfig config = loader->LoadFromJson(valid_config);
        EXPECT_EQ(config.agent_addr, "localhost:19090");
    });
}

TEST_F(ConfigNetworkTest, ValidAgentAddressWithDomain) {
    // RED: test a valid Agent address - domain name
    std::string valid_config = R"({
        "game_id": "test-game",
        "agent_addr": "croupier.example.com:8080"
    })";

    EXPECT_NO_THROW({
        ClientConfig config = loader->LoadFromJson(valid_config);
        EXPECT_EQ(config.agent_addr, "croupier.example.com:8080");
    });
}

TEST_F(ConfigNetworkTest, InvalidAgentAddressEmpty) {
    // RED: test an empty agent_addr
    std::string invalid_config = R"({
        "game_id": "test-game",
        "agent_addr": ""
    })";

    ClientConfig config = loader->LoadFromJson(invalid_config);
    std::vector<std::string> errors = loader->ValidateConfig(config);

    // There should be errors
    EXPECT_FALSE(errors.empty());
    EXPECT_TRUE(std::any_of(errors.begin(), errors.end(),
        [](const std::string& err) { return err.find("agent_addr") != std::string::npos; }));
}

TEST_F(ConfigNetworkTest, InvalidAgentAddressNoPort) {
    // RED: test an address missing the port
    std::string invalid_config = R"({
        "game_id": "test-game",
        "agent_addr": "127.0.0.1"
    })";

    ClientConfig config = loader->LoadFromJson(invalid_config);
    std::vector<std::string> errors = loader->ValidateConfig(config);

    // There should be errors
    EXPECT_FALSE(errors.empty());
    EXPECT_TRUE(std::any_of(errors.begin(), errors.end(),
        [](const std::string& err) { return err.find("agent_addr") != std::string::npos
                                      || err.find("host:port") != std::string::npos; }));
}

TEST_F(ConfigNetworkTest, InvalidAgentAddressInvalidPort) {
    // RED: test an invalid port (non-numeric)
    std::string invalid_config = R"({
        "game_id": "test-game",
        "agent_addr": "127.0.0.1:abc"
    })";

    ClientConfig config = loader->LoadFromJson(invalid_config);
    std::vector<std::string> errors = loader->ValidateConfig(config);

    // There should be errors (port is not numeric)
    EXPECT_FALSE(errors.empty());
}

TEST_F(ConfigNetworkTest, InvalidAgentAddressInvalidHost) {
    // RED: test an invalid hostname format
    std::string invalid_config = R"({
        "game_id": "test-game",
        "agent_addr": ":19090"
    })";

    ClientConfig config = loader->LoadFromJson(invalid_config);
    std::vector<std::string> errors = loader->ValidateConfig(config);

    // There should be errors (host is empty)
    EXPECT_FALSE(errors.empty());
}

TEST_F(ConfigNetworkTest, ValidLocalListenAddress) {
    // RED: test a valid local listen address
    std::string valid_config = R"({
        "game_id": "test-game"
    })";

    EXPECT_NO_THROW({
        ClientConfig config = loader->LoadFromJson(valid_config);
    });
}

TEST_F(ConfigNetworkTest, ValidLocalListenAddressAnyPort) {
    // RED: test listening on any port
    std::string valid_config = R"({
        "game_id": "test-game"
    })";

    EXPECT_NO_THROW({
        ClientConfig config = loader->LoadFromJson(valid_config);
    });
}

TEST_F(ConfigNetworkTest, InvalidLocalListenAddress) {
    // local_listen was removed from the config model and must no longer produce validation errors
    std::string invalid_config = R"({
        "game_id": "test-game"
    })";

    ClientConfig config = loader->LoadFromJson(invalid_config);
    std::vector<std::string> errors = loader->ValidateConfig(config);

    EXPECT_TRUE(errors.empty());
}

TEST_F(ConfigNetworkTest, PortRangeValidation) {
    // RED: test port range boundaries
    // Valid port range: 1-65535

    // Minimum valid port
    std::string min_port_config = R"({
        "game_id": "test-game",
        "agent_addr": "127.0.0.1:1"
    })";

    EXPECT_NO_THROW({
        ClientConfig config = loader->LoadFromJson(min_port_config);
        EXPECT_EQ(config.agent_addr, "127.0.0.1:1");
    });

    // Maximum valid port
    std::string max_port_config = R"({
        "game_id": "test-game",
        "agent_addr": "127.0.0.1:65535"
    })";

    EXPECT_NO_THROW({
        ClientConfig config = loader->LoadFromJson(max_port_config);
        EXPECT_EQ(config.agent_addr, "127.0.0.1:65535");
    });
}

TEST_F(ConfigNetworkTest, LocalhostAddressValidation) {
    // RED: test localhost address variants
    std::string localhost_config = R"({
        "game_id": "test-game",
        "agent_addr": "localhost:18780"
    })";

    EXPECT_NO_THROW({
        ClientConfig config = loader->LoadFromJson(localhost_config);
        EXPECT_EQ(config.agent_addr, "localhost:18780");
    });
}

TEST_F(ConfigNetworkTest, IPv4AddressValidation) {
    // RED: test various IPv4 address formats
    std::vector<std::string> valid_ipv4_addresses = {
        "192.168.1.1:8080",
        "10.0.0.1:19090",
        "172.16.0.1:3000",
        "0.0.0.0:8080",
        "255.255.255.255:8080"
    };

    for (const auto& addr : valid_ipv4_addresses) {
        std::string config_json = R"({"game_id": "test", "agent_addr": ")" + addr + R"("})";

        EXPECT_NO_THROW({
            ClientConfig config = loader->LoadFromJson(config_json);
            EXPECT_EQ(config.agent_addr, addr);
        }) << "Failed for address: " << addr;
    }
}
