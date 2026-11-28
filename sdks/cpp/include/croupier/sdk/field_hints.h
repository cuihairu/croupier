// Croupier SDK field hints helper (x-ui-* presentation contract).
//
// Contract: docs/architecture/presentation-hints.md
// Usage:
//   FunctionDescriptor desc = ...;
//   croupier::sdk::SetFieldWidget(desc, "id", "Select");
//   croupier::sdk::SetFieldHint(desc, "id", "x-options-source", {{"functionId","player.list"}});
//
// Requires nlohmann/json (a PUBLIC vcpkg dependency, already available to SDK consumers).

#pragma once

#include "croupier/sdk/croupier_client.h"

#include <nlohmann/json.hpp>

#include <cctype>
#include <string>

namespace croupier::sdk {

// Merge a single x-* hint into properties[field] of input_schema.
// Creates an object skeleton when the schema is empty; repeated sets overwrite;
// an invalid hint (no x-/x_ prefix) or an empty field returns false without modifying the descriptor.
inline bool SetFieldHint(FunctionDescriptor& descriptor, const std::string& field,
                         const std::string& hint, const nlohmann::json& value) {
    if (field.empty() || hint.size() < 3) {
        return false;
    }
    const char c0 = static_cast<char>(std::tolower(static_cast<unsigned char>(hint[0])));
    if (c0 != 'x' || (hint[1] != '-' && hint[1] != '_')) {
        return false;
    }
    const std::string normalized = "x-" + hint.substr(2);
    if (normalized.size() < 3) {
        return false;
    }

    nlohmann::json schema = nlohmann::json::object();
    if (!descriptor.input_schema.empty()) {
        try {
            schema = nlohmann::json::parse(descriptor.input_schema);
        } catch (...) {
            return false;
        }
        if (!schema.is_object()) {
            return false;
        }
    }
    if (!schema.contains("type")) {
        schema["type"] = "object";
    }
    if (!schema.contains("properties") || !schema["properties"].is_object()) {
        schema["properties"] = nlohmann::json::object();
    }
    nlohmann::json& properties = schema["properties"];
    if (!properties.contains(field) || !properties[field].is_object()) {
        properties[field] = nlohmann::json::object();
    }
    properties[field][normalized] = value;
    descriptor.input_schema = schema.dump();
    return true;
}

// Equivalent to SetFieldHint(descriptor, field, "x-widget", widget).
inline bool SetFieldWidget(FunctionDescriptor& descriptor, const std::string& field,
                           const std::string& widget) {
    if (widget.empty()) {
        return false;
    }
    return SetFieldHint(descriptor, field, "x-widget", nlohmann::json(widget));
}

}  // namespace croupier::sdk
