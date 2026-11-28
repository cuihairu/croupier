#include <gtest/gtest.h>
#include "croupier/sdk/config/client_config_loader.h"
#include "croupier/sdk/croupier_client.h"
#include <fstream>

using namespace croupier::sdk;
using namespace croupier::sdk::config;

// Test fixture: security config validation tests
class ConfigSecurityTest : public ::testing::Test {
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

        // clean up TLS test files
        std::remove("test_cert.pem");
        std::remove("test_key.pem");
        std::remove("test_ca.pem");
    }

    // Helper: create a temporary test file
    std::string CreateTempFile(const std::string& content) {
        std::string filename = "test_security_config_" + std::to_string(test_files.size()) + ".json";
        std::ofstream file(filename);
        file << content;
        file.close();
        test_files.push_back(filename);
        return filename;
    }

    // Helper: create test TLS certificate files
    void CreateTestTLSFiles() {
        std::ofstream cert("test_cert.pem");
        cert << "-----BEGIN CERTIFICATE-----\n";
        cert << "MIIC9jCCAd4CCQD2rKLXz0BqczANBgkqhkiG9w0BAQsFADANBgkqhkiG9w0BAQsF\n";
        cert << "-----END CERTIFICATE-----\n";
        cert.close();

        std::ofstream key("test_key.pem");
        key << "-----BEGIN PRIVATE KEY-----\n";
        key << "MIIEvQIBADANBgkqhkiG9w0BAQEFAASCBC0wggKJAgEAAoIBAQD\n";
        key << "-----END PRIVATE KEY-----\n";
        key.close();

        std::ofstream ca("test_ca.pem");
        ca << "-----BEGIN CERTIFICATE-----\n";
        ca << "MIIC9jCCAd4CCQD2rKLXz0BqczANBgkqhkiG9w0BAQsFADANBgkqhkiG9w0BAQsF\n";
        ca << "-----END CERTIFICATE-----\n";
        ca.close();
    }

    std::unique_ptr<ClientConfigLoader> loader;
    std::vector<std::string> test_files;
};

// ========== Test cases ==========

TEST_F(ConfigSecurityTest, ValidateTlsConfigValid) {
    // RED: test a valid TLS config (files exist)
    CreateTestTLSFiles();

    std::string config_json = R"({
        "game_id": "test-game",
        "insecure": false,
        "cert_file": "test_cert.pem",
        "key_file": "test_key.pem",
        "ca_file": "test_ca.pem",
        "server_name": "example.com"
    })";

    ClientConfig config = loader->LoadFromJson(config_json);
    std::vector<std::string> errors = loader->ValidateConfig(config);

    // there should be no errors (all files exist)
    EXPECT_TRUE(errors.empty()) << "Expected no errors, but got: " << (errors.empty() ? "" : errors[0]);
}

TEST_F(ConfigSecurityTest, ValidateTlsConfigMissingCertFile) {
    // RED: test a missing certificate file
    std::string config_json = R"({
        "game_id": "test-game",
        "insecure": false,
        "cert_file": "",
        "key_file": "test_key.pem"
    })";

    ClientConfig config = loader->LoadFromJson(config_json);
    std::vector<std::string> errors = loader->ValidateConfig(config);

    // there should be an error: cert_file is required
    EXPECT_FALSE(errors.empty());
    EXPECT_TRUE(std::any_of(errors.begin(), errors.end(),
        [](const std::string& err) { return err.find("cert_file is required") != std::string::npos; }));
}

TEST_F(ConfigSecurityTest, ValidateTlsConfigCertFileNotFound) {
    // RED: test a certificate file that does not exist
    std::string config_json = R"({
        "game_id": "test-game",
        "insecure": false,
        "cert_file": "nonexistent_cert.pem",
        "key_file": "test_key.pem",
        "ca_file": "test_ca.pem"
    })";

    ClientConfig config = loader->LoadFromJson(config_json);
    std::vector<std::string> errors = loader->ValidateConfig(config);

    // there should be an error: cert_file does not exist
    EXPECT_FALSE(errors.empty());
    EXPECT_TRUE(std::any_of(errors.begin(), errors.end(),
        [](const std::string& err) { return err.find("cert_file does not exist") != std::string::npos; }));
}

TEST_F(ConfigSecurityTest, ValidateTlsConfigMissingKeyFile) {
    // RED: test a missing key file
    CreateTestTLSFiles();

    std::string config_json = R"({
        "game_id": "test-game",
        "insecure": false,
        "cert_file": "test_cert.pem",
        "key_file": "",
        "ca_file": "test_ca.pem"
    })";

    ClientConfig config = loader->LoadFromJson(config_json);
    std::vector<std::string> errors = loader->ValidateConfig(config);

    // there should be an error: key_file is required
    EXPECT_FALSE(errors.empty());
    EXPECT_TRUE(std::any_of(errors.begin(), errors.end(),
        [](const std::string& err) { return err.find("key_file is required") != std::string::npos; }));
}

TEST_F(ConfigSecurityTest, ValidateTlsConfigKeyFileNotFound) {
    // RED: test a key file that does not exist
    CreateTestTLSFiles();

    std::string config_json = R"({
        "game_id": "test-game",
        "insecure": false,
        "cert_file": "test_cert.pem",
        "key_file": "nonexistent_key.pem",
        "ca_file": "test_ca.pem"
    })";

    ClientConfig config = loader->LoadFromJson(config_json);
    std::vector<std::string> errors = loader->ValidateConfig(config);

    // there should be an error: key_file does not exist
    EXPECT_FALSE(errors.empty());
    EXPECT_TRUE(std::any_of(errors.begin(), errors.end(),
        [](const std::string& err) { return err.find("key_file does not exist") != std::string::npos; }));
}

TEST_F(ConfigSecurityTest, ValidateTlsConfigMissingCaFile) {
    // RED: test a missing CA file
    CreateTestTLSFiles();

    std::string config_json = R"({
        "game_id": "test-game",
        "insecure": false,
        "cert_file": "test_cert.pem",
        "key_file": "test_key.pem",
        "ca_file": ""
    })";

    ClientConfig config = loader->LoadFromJson(config_json);
    std::vector<std::string> errors = loader->ValidateConfig(config);

    // there should be an error: ca_file is required
    EXPECT_FALSE(errors.empty());
    EXPECT_TRUE(std::any_of(errors.begin(), errors.end(),
        [](const std::string& err) { return err.find("ca_file is required") != std::string::npos; }));
}

TEST_F(ConfigSecurityTest, ValidateTlsConfigCaFileNotFound) {
    // RED: test a CA file that does not exist
    CreateTestTLSFiles();

    std::string config_json = R"({
        "game_id": "test-game",
        "insecure": false,
        "cert_file": "test_cert.pem",
        "key_file": "test_key.pem",
        "ca_file": "nonexistent_ca.pem"
    })";

    ClientConfig config = loader->LoadFromJson(config_json);
    std::vector<std::string> errors = loader->ValidateConfig(config);

    // there should be an error: ca_file does not exist
    EXPECT_FALSE(errors.empty());
    EXPECT_TRUE(std::any_of(errors.begin(), errors.end(),
        [](const std::string& err) { return err.find("ca_file does not exist") != std::string::npos; }));
}

TEST_F(ConfigSecurityTest, ValidateTlsConfigWithServerName) {
    // RED: test a TLS config with server_name
    CreateTestTLSFiles();

    std::string config_json = R"({
        "game_id": "test-game",
        "insecure": false,
        "cert_file": "test_cert.pem",
        "key_file": "test_key.pem",
        "ca_file": "test_ca.pem",
        "server_name": "croupier.example.com"
    })";

    ClientConfig config = loader->LoadFromJson(config_json);
    std::vector<std::string> errors = loader->ValidateConfig(config);

    // there should be no errors
    EXPECT_TRUE(errors.empty());
}

TEST_F(ConfigSecurityTest, ValidateTlsConfigMissingServerName) {
    // RED: test a missing server_name
    CreateTestTLSFiles();

    std::string config_json = R"({
        "game_id": "test-game",
        "insecure": false,
        "cert_file": "test_cert.pem",
        "key_file": "test_key.pem",
        "ca_file": "test_ca.pem",
        "server_name": ""
    })";

    ClientConfig config = loader->LoadFromJson(config_json);
    std::vector<std::string> errors = loader->ValidateConfig(config);

    // there should be an error: server_name is required
    EXPECT_FALSE(errors.empty());
    EXPECT_TRUE(std::any_of(errors.begin(), errors.end(),
        [](const std::string& err) { return err.find("server_name is required") != std::string::npos; }));
}

TEST_F(ConfigSecurityTest, ValidateTlsConfigInsecureFlag) {
    // RED: test that insecure=true does not require TLS config
    std::string config_json = R"({
        "game_id": "test-game",
        "insecure": true
    })";

    ClientConfig config = loader->LoadFromJson(config_json);
    std::vector<std::string> errors = loader->ValidateConfig(config);

    // with insecure=true, no TLS config is needed, so there should be no errors
    EXPECT_TRUE(errors.empty());
}

TEST_F(ConfigSecurityTest, ValidateAuthConfigValid) {
    // RED: test a valid auth config
    std::string config_json = R"({
        "game_id": "test-game",
        "auth_token": "Bearer my-jwt-token-12345"
    })";

    ClientConfig config = loader->LoadFromJson(config_json);
    std::vector<std::string> errors = loader->ValidateConfig(config);

    // there should be no errors
    EXPECT_TRUE(errors.empty());
}

TEST_F(ConfigSecurityTest, ValidateAuthTokenWithBearerPrefix) {
    // RED: test auth_token with a Bearer prefix
    std::string config_json = R"({
        "game_id": "test-game",
        "auth_token": "Bearer eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9"
    })";

    ClientConfig config = loader->LoadFromJson(config_json);
    std::vector<std::string> errors = loader->ValidateConfig(config);

    // there should be no errors
    EXPECT_TRUE(errors.empty());
    EXPECT_EQ(config.auth_token, "Bearer eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9");
}

TEST_F(ConfigSecurityTest, ValidateAuthTokenWithoutBearerPrefix) {
    // RED: test auth_token without a Bearer prefix
    std::string config_json = R"({
        "game_id": "test-game",
        "auth_token": "my-token-without-bearer"
    })";

    ClientConfig config = loader->LoadFromJson(config_json);
    std::vector<std::string> errors = loader->ValidateConfig(config);

    // there should be an error: auth_token should start with 'Bearer '
    EXPECT_FALSE(errors.empty());
    EXPECT_TRUE(std::any_of(errors.begin(), errors.end(),
        [](const std::string& err) { return err.find("auth_token should start with 'Bearer '") != std::string::npos; }));
}

TEST_F(ConfigSecurityTest, ValidateAuthTokenEmpty) {
    // RED: test an empty auth_token (allowed)
    std::string config_json = R"({
        "game_id": "test-game",
        "auth_token": ""
    })";

    ClientConfig config = loader->LoadFromJson(config_json);
    std::vector<std::string> errors = loader->ValidateConfig(config);

    // an empty auth_token is allowed, so there should be no errors
    EXPECT_TRUE(errors.empty());
}

TEST_F(ConfigSecurityTest, ValidateAuthConfigWithHeaders) {
    // RED: test an auth config with headers
    std::string config_json = R"({
        "game_id": "test-game",
        "auth_token": "Bearer token123",
        "headers": {
            "X-Custom-Header": "custom-value",
            "X-Game-Version": "1.0.0"
        }
    })";

    ClientConfig config = loader->LoadFromJson(config_json);
    std::vector<std::string> errors = loader->ValidateConfig(config);

    // there should be no errors
    EXPECT_TRUE(errors.empty());
    EXPECT_EQ(config.headers.size(), 2U);
}

TEST_F(ConfigSecurityTest, ValidateSecurityConfigProduction) {
    // RED: test production security config
    CreateTestTLSFiles();

    std::string config_json = R"({
        "game_id": "prod-game",
        "env": "production",
        "insecure": false,
        "cert_file": "test_cert.pem",
        "key_file": "test_key.pem",
        "ca_file": "test_ca.pem",
        "server_name": "prod.croupier.io",
        "auth_token": "Bearer prod-token-xyz"
    })";

    ClientConfig config = loader->LoadFromJson(config_json);
    std::vector<std::string> errors = loader->ValidateConfig(config);

    // production should have a complete security config
    EXPECT_TRUE(errors.empty());
    EXPECT_FALSE(config.insecure);
    EXPECT_FALSE(config.auth_token.empty());
}

TEST_F(ConfigSecurityTest, ValidateSecurityConfigDevelopment) {
    // RED: test that development may use insecure=true
    std::string config_json = R"({
        "game_id": "dev-game",
        "env": "development",
        "insecure": true
    })";

    ClientConfig config = loader->LoadFromJson(config_json);
    std::vector<std::string> errors = loader->ValidateConfig(config);

    // development allows insecure=true
    EXPECT_TRUE(errors.empty());
    EXPECT_TRUE(config.insecure);
}

TEST_F(ConfigSecurityTest, ValidateSecurityConfigStaging) {
    // RED: test that staging should use TLS
    CreateTestTLSFiles();

    std::string config_json = R"({
        "game_id": "staging-game",
        "env": "staging",
        "insecure": false,
        "cert_file": "test_cert.pem",
        "key_file": "test_key.pem",
        "ca_file": "test_ca.pem",
        "server_name": "staging.croupier.io"
    })";

    ClientConfig config = loader->LoadFromJson(config_json);
    std::vector<std::string> errors = loader->ValidateConfig(config);

    // staging should have TLS
    EXPECT_TRUE(errors.empty());
    EXPECT_EQ(config.env, "staging");
}

TEST_F(ConfigSecurityTest, ValidateSecurityConfigPartial) {
    // RED: test a partial TLS config (some files missing)
    CreateTestTLSFiles();

    // cert and key present, but ca missing
    std::string config_json = R"({
        "game_id": "test-game",
        "insecure": false,
        "cert_file": "test_cert.pem",
        "key_file": "test_key.pem",
        "ca_file": "",
        "server_name": "example.com"
    })";

    ClientConfig config = loader->LoadFromJson(config_json);
    std::vector<std::string> errors = loader->ValidateConfig(config);

    // there should be an error: ca_file missing
    EXPECT_FALSE(errors.empty());
    EXPECT_TRUE(std::any_of(errors.begin(), errors.end(),
        [](const std::string& err) { return err.find("ca_file") != std::string::npos; }));
}
