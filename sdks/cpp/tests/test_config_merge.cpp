#include <gtest/gtest.h>
#include "croupier/sdk/config/client_config_loader.h"
#include "croupier/sdk/croupier_client.h"

using namespace croupier::sdk;
using namespace croupier::sdk::config;

// Test fixture: config merge tests
class ConfigMergeTest : public ::testing::Test {
protected:
    void SetUp() override {
        loader = std::make_unique<ClientConfigLoader>();
    }

    void TearDown() override {
        // Cleanup
    }

    // Helper: create the base config
    ClientConfig CreateBaseConfig() {
        ClientConfig config;
        config.game_id = "base-game";
        config.env = "development";
        config.service_id = "base-service";
        config.agent_addr = "127.0.0.1:19090";
        config.timeout_seconds = 30;
        config.insecure = true;
        return config;
    }

    // Helper: create the overlay config
    ClientConfig CreateOverlayConfig() {
        ClientConfig config;
        config.game_id = "overlay-game";
        config.env = "production";
        config.agent_addr = "192.168.1.1:8080";
        config.timeout_seconds = 60;
        config.insecure = false;
        return config;
    }

    std::unique_ptr<ClientConfigLoader> loader;
};

// ========== Test cases ==========

TEST_F(ConfigMergeTest, MergeConfigsBasic) {
    // RED: test basic config merge
    ClientConfig base = CreateBaseConfig();
    ClientConfig overlay = CreateOverlayConfig();

    ClientConfig result = loader->MergeConfigs(base, overlay);

    // overlay values should override base
    EXPECT_EQ(result.game_id, "overlay-game");
    EXPECT_EQ(result.env, "production");
    EXPECT_EQ(result.agent_addr, "192.168.1.1:8080");
    EXPECT_EQ(result.timeout_seconds, 60);
    EXPECT_FALSE(result.insecure);  // booleans are always applied

    // values unique to base should be preserved
    EXPECT_EQ(result.service_id, "base-service");
}

TEST_F(ConfigMergeTest, MergeConfigsOverlayPriority) {
    // RED: test overlay priority
    ClientConfig base;
    base.game_id = "base-game";
    base.env = "development";
    base.service_id = "base-service";
    base.agent_addr = "127.0.0.1:19090";

    ClientConfig overlay;
    overlay.game_id = "overlay-game";  // overrides
    overlay.env = "";  // empty, does not override
    overlay.service_id = "";  // empty, does not override
    overlay.agent_addr = "10.0.0.1:9999";  // overrides

    ClientConfig result = loader->MergeConfigs(base, overlay);

    EXPECT_EQ(result.game_id, "overlay-game");  // overridden
    EXPECT_EQ(result.env, "development");  // base value preserved
    EXPECT_EQ(result.service_id, "base-service");  // base value preserved
    EXPECT_EQ(result.agent_addr, "10.0.0.1:9999");  // overridden
}

TEST_F(ConfigMergeTest, MergeConfigsPartialOverride) {
    // RED: test partial override
    ClientConfig base;
    base.game_id = "base-game";
    base.env = "development";
    base.service_id = "base-service";
    base.agent_addr = "127.0.0.1:19090";
    base.timeout_seconds = 30;

    ClientConfig overlay;
    overlay.game_id = "overlay-game";  // overrides only some fields
    overlay.timeout_seconds = 60;

    ClientConfig result = loader->MergeConfigs(base, overlay);

    EXPECT_EQ(result.game_id, "overlay-game");  // overridden
    EXPECT_EQ(result.env, "development");  // base value preserved
    EXPECT_EQ(result.service_id, "base-service");  // base value preserved
    EXPECT_EQ(result.agent_addr, "127.0.0.1:19091");  // base value preserved
    EXPECT_EQ(result.timeout_seconds, 60);  // overridden
}

TEST_F(ConfigMergeTest, MergeConfigsEmptyBase) {
    // RED: test empty base config
    ClientConfig base;  // default-constructed, all fields empty or default
    base.service_id = "base-service";  // set one field

    ClientConfig overlay;
    overlay.game_id = "overlay-game";
    overlay.env = "production";
    overlay.agent_addr = "192.168.1.1:8080";

    ClientConfig result = loader->MergeConfigs(base, overlay);

    // overlay values should be applied
    EXPECT_EQ(result.game_id, "overlay-game");
    EXPECT_EQ(result.env, "production");
    EXPECT_EQ(result.agent_addr, "192.168.1.1:8080");
    EXPECT_EQ(result.service_id, "base-service");  // base value preserved
}

TEST_F(ConfigMergeTest, MergeConfigsEmptyOverlay) {
    // RED: test empty overlay config
    ClientConfig base = CreateBaseConfig();

    ClientConfig overlay;  // empty overlay

    ClientConfig result = loader->MergeConfigs(base, overlay);

    // base values should be used entirely
    EXPECT_EQ(result.game_id, "base-game");
    EXPECT_EQ(result.env, "development");
    EXPECT_EQ(result.service_id, "base-service");
    EXPECT_EQ(result.agent_addr, "127.0.0.1:19091");
    EXPECT_EQ(result.timeout_seconds, 30);
}

TEST_F(ConfigMergeTest, MergeConfigsHeaders) {
    // RED: test headers merge
    ClientConfig base;
    base.game_id = "base-game";
    base.headers["X-Base-Header"] = "base-value";
    base.headers["X-Common-Header"] = "common-base-value";

    ClientConfig overlay;
    overlay.game_id = "overlay-game";
    overlay.headers["X-Overlay-Header"] = "overlay-value";
    overlay.headers["X-Common-Header"] = "common-overlay-value";  // overrides the base value

    ClientConfig result = loader->MergeConfigs(base, overlay);

    // check game_id
    EXPECT_EQ(result.game_id, "overlay-game");

    // check headers
    EXPECT_EQ(result.headers.size(), 3U);
    EXPECT_EQ(result.headers["X-Base-Header"], "base-value");  // base entry preserved
    EXPECT_EQ(result.headers["X-Overlay-Header"], "overlay-value");  // overlay entry added
    EXPECT_EQ(result.headers["X-Common-Header"], "common-overlay-value");  // overlay overrides base
}

TEST_F(ConfigMergeTest, MergeConfigsSecurityConfig) {
    // RED: test security config merge
    ClientConfig base;
    base.game_id = "base-game";
    base.cert_file = "/base/cert.pem";
    base.key_file = "/base/key.pem";
    base.ca_file = "/base/ca.pem";
    base.server_name = "base.example.com";
    base.insecure = true;

    ClientConfig overlay;
    overlay.game_id = "overlay-game";
    overlay.cert_file = "/overlay/cert.pem";  // overrides
    overlay.key_file = "";  // empty, does not override
    overlay.ca_file = "/overlay/ca.pem";  // overrides
    overlay.server_name = "";  // empty, does not override
    overlay.insecure = false;  // booleans are always applied

    ClientConfig result = loader->MergeConfigs(base, overlay);

    EXPECT_EQ(result.game_id, "overlay-game");
    EXPECT_EQ(result.cert_file, "/overlay/cert.pem");  // overridden
    EXPECT_EQ(result.key_file, "/base/key.pem");  // base value preserved
    EXPECT_EQ(result.ca_file, "/overlay/ca.pem");  // overridden
    EXPECT_EQ(result.server_name, "base.example.com");  // base value preserved
    EXPECT_FALSE(result.insecure);  // booleans are always applied
}

TEST_F(ConfigMergeTest, MergeConfigsAuthConfig) {
    // RED: test auth config merge
    ClientConfig base;
    base.game_id = "base-game";
    base.auth_token = "Bearer base-token";
    base.provider_lang = "cpp";
    base.provider_sdk = "croupier-cpp-sdk";

    ClientConfig overlay;
    overlay.game_id = "overlay-game";
    overlay.auth_token = "Bearer overlay-token";  // overrides
    overlay.provider_lang = "";  // empty, does not override
    overlay.provider_sdk = "";  // empty, does not override

    ClientConfig result = loader->MergeConfigs(base, overlay);

    EXPECT_EQ(result.game_id, "overlay-game");
    EXPECT_EQ(result.auth_token, "Bearer overlay-token");  // overridden
    EXPECT_EQ(result.provider_lang, "cpp");  // base value preserved
    EXPECT_EQ(result.provider_sdk, "croupier-cpp-sdk");  // base value preserved
}

TEST_F(ConfigMergeTest, MergeConfigsComplexTypes) {
    // RED: test complex type merge
    ClientConfig base;
    base.game_id = "base-game";
    base.timeout_seconds = 30;
    base.auto_reconnect = true;
    base.reconnect_interval_seconds = 5;
    base.reconnect_max_attempts = 0;
    base.headers["X-Base"] = "base-value";

    ClientConfig overlay;
    overlay.game_id = "overlay-game";
    overlay.timeout_seconds = 60;  // overrides (> 0)
    overlay.timeout_seconds = 0;  // does not override (= 0)
    overlay.auto_reconnect = false;  // booleans are always applied
    overlay.headers["X-Overlay"] = "overlay-value";

    ClientConfig result = loader->MergeConfigs(base, overlay);

    EXPECT_EQ(result.game_id, "overlay-game");
    EXPECT_EQ(result.timeout_seconds, 30);  // 0 does not override, base's 30 preserved
    EXPECT_FALSE(result.auto_reconnect);  // boolean applied
    EXPECT_EQ(result.reconnect_interval_seconds, 5);  // base value preserved
    EXPECT_EQ(result.reconnect_max_attempts, 0);  // base value preserved

    // check headers
    EXPECT_EQ(result.headers.size(), 2U);
    EXPECT_EQ(result.headers["X-Base"], "base-value");
    EXPECT_EQ(result.headers["X-Overlay"], "overlay-value");
}

TEST_F(ConfigMergeTest, MergeConfigsAllEmptyFields) {
    // RED: test the case where all fields are empty
    ClientConfig base;  // all fields default/empty
    ClientConfig overlay;  // all fields default/empty

    ClientConfig result = loader->MergeConfigs(base, overlay);

    // the result should also be defaults
    EXPECT_TRUE(result.game_id.empty());
    EXPECT_TRUE(result.env.empty() || result.env == "development");  // may have a default value
    EXPECT_TRUE(result.agent_addr.empty() || result.agent_addr == "127.0.0.1:19091");  // may have a default value
}

TEST_F(ConfigMergeTest, MergeConfigsNumericValues) {
    // RED: test numeric config merge
    ClientConfig base;
    base.game_id = "base-game";
    base.timeout_seconds = 30;
    base.heartbeat_interval = 60;
    base.reconnect_interval_seconds = 5;
    base.reconnect_max_attempts = 10;

    ClientConfig overlay;
    overlay.game_id = "overlay-game";
    overlay.timeout_seconds = 90;  // > 0, should override
    overlay.timeout_seconds = 0;  // = 0, does not override
    overlay.heartbeat_interval = 120;  // overrides
    overlay.reconnect_interval_seconds = 0;  // = 0, does not override
    overlay.reconnect_max_attempts = 5;  // overrides

    ClientConfig result = loader->MergeConfigs(base, overlay);

    EXPECT_EQ(result.game_id, "overlay-game");
    EXPECT_EQ(result.timeout_seconds, 30);  // 0 does not override, 30 preserved
    EXPECT_EQ(result.heartbeat_interval, 120);  // overridden
    EXPECT_EQ(result.reconnect_interval_seconds, 5);  // 0 does not override, 5 preserved
    EXPECT_EQ(result.reconnect_max_attempts, 5);  // overridden
}

TEST_F(ConfigMergeTest, MergeConfigsMultipleOverlays) {
    // RED: test multiple merges (chained merges)
    ClientConfig base;
    base.game_id = "base-game";
    base.env = "development";
    base.timeout_seconds = 30;

    // first merge
    ClientConfig overlay1;
    overlay1.game_id = "overlay1-game";
    overlay1.agent_addr = "192.168.1.1:8080";
    overlay1.timeout_seconds = 60;

    ClientConfig result1 = loader->MergeConfigs(base, overlay1);
    EXPECT_EQ(result1.game_id, "overlay1-game");
    EXPECT_EQ(result1.env, "development");  // preserved from base
    EXPECT_EQ(result1.agent_addr, "192.168.1.1:8080");  // from overlay1
    EXPECT_EQ(result1.timeout_seconds, 60);  // from overlay1

    // second merge (based on the first result)
    ClientConfig overlay2;
    overlay2.agent_addr = result1.agent_addr;  // explicitly keeps the first result
    overlay2.env = "production";  // overrides
    overlay2.timeout_seconds = 90;  // overrides the previous 60

    ClientConfig result2 = loader->MergeConfigs(result1, overlay2);
    EXPECT_EQ(result2.game_id, "overlay1-game");  // first result preserved
    EXPECT_EQ(result2.env, "production");  // overridden
    EXPECT_EQ(result2.agent_addr, "192.168.1.1:8080");  // first result preserved
    EXPECT_EQ(result2.timeout_seconds, 90);  // overridden by the second merge
}

TEST_F(ConfigMergeTest, MergeConfigsPreservesBaseDefaults) {
    // RED: test that merging preserves base defaults
    ClientConfig base = CreateBaseConfig();  // has a complete config
    base.headers["X-Default"] = "default-value";

    ClientConfig overlay;
    overlay.game_id = "overlay-game";  // overrides only one field

    ClientConfig result = loader->MergeConfigs(base, overlay);

    // overridden field
    EXPECT_EQ(result.game_id, "overlay-game");

    // non-overridden fields should be preserved
    EXPECT_EQ(result.env, "development");
    EXPECT_EQ(result.service_id, "base-service");
    EXPECT_EQ(result.agent_addr, "127.0.0.1:19091");
    EXPECT_EQ(result.timeout_seconds, 30);
    EXPECT_TRUE(result.insecure);

    // headers should be fully preserved
    EXPECT_EQ(result.headers.size(), 1U);
    EXPECT_EQ(result.headers["X-Default"], "default-value");
}
