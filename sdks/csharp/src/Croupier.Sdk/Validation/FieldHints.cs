// Copyright 2025 Croupier Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

using System.Text.Json;
using Croupier.Sdk.Models;

namespace Croupier.Sdk.Validation;

/// <summary>
/// F: the x-ui presentation-hints convenience layer (the contract lives in docs/architecture/presentation-hints.md).
/// Merges x-* presentation intent into a function descriptor's input schema so the Dashboard can generate friendlier forms.
/// </summary>
public static class FieldHints
{
    /// <summary>
    /// Merges a single x-* hint into properties[field] of the input schema.
    /// Creates an object skeleton when the schema is empty; repeated calls overwrite;
    /// throws <see cref="ArgumentException"/> when the hint is illegal (not x-/x_ prefixed) or the field is empty.
    /// </summary>
    /// <returns>The merged new descriptor (immutable style; the original descriptor is untouched)</returns>
    public static FunctionDescriptor SetFieldHint(FunctionDescriptor descriptor, string field,
        string hint, JsonElement value)
    {
        var normalized = NormalizeHintKey(hint)
            ?? throw new ArgumentException(
                $"hint \"{hint}\" must be an x- extension key (e.g. x-widget)", nameof(hint));
        if (string.IsNullOrWhiteSpace(field))
        {
            throw new ArgumentException("field key is required for SetFieldHint", nameof(field));
        }

        // Immutable style: clone the descriptor before mutating (keeps the caller's original object unpolluted)
        var workingDescriptor = JsonSerializer.Deserialize<FunctionDescriptor>(
            JsonSerializer.Serialize(descriptor));
        if (workingDescriptor == null)
        {
            throw new ArgumentException("descriptor could not be cloned", nameof(descriptor));
        }
        var schema = ParseSchemaObject(workingDescriptor.InputSchema);
        var properties = schema.TryGetValue("properties", out var propertiesElement)
                && propertiesElement.ValueKind == JsonValueKind.Object
            ? JsonElementToMutable(propertiesElement)
            : new Dictionary<string, JsonElement>();

        var fieldObject = properties.TryGetValue(field, out var fieldElement)
                && fieldElement.ValueKind == JsonValueKind.Object
            ? JsonElementToMutable(fieldElement)
            : new Dictionary<string, JsonElement>();
        fieldObject[normalized] = value.Clone();
        properties[field] = JsonSerializer.SerializeToElement(fieldObject);

        schema["properties"] = JsonSerializer.SerializeToElement(properties);
        workingDescriptor.InputSchema = JsonSerializer.Serialize(schema, new JsonSerializerOptions
        {
            WriteIndented = false,
        });
        return workingDescriptor;
    }

    /// <summary>Equivalent to <see cref="SetFieldHint"/>(descriptor, field, "x-widget", widget).</summary>
    public static FunctionDescriptor SetFieldWidget(FunctionDescriptor descriptor, string field,
        string widget)
    {
        if (string.IsNullOrWhiteSpace(widget))
        {
            throw new ArgumentException("widget is required for SetFieldWidget", nameof(widget));
        }
        return SetFieldHint(descriptor, field, "x-widget",
            JsonSerializer.SerializeToElement(widget));
    }

    private static string? NormalizeHintKey(string hint)
    {
        if (string.IsNullOrWhiteSpace(hint) || hint.Trim().Length < 3)
        {
            return null;
        }
        var trimmed = hint.Trim();
        var first = char.ToLowerInvariant(trimmed[0]);
        if (first != 'x' || (trimmed[1] != '-' && trimmed[1] != '_'))
        {
            return null;
        }
        return "x-" + trimmed[2..];
    }

    private static Dictionary<string, JsonElement> ParseSchemaObject(string? raw)
    {
        if (string.IsNullOrWhiteSpace(raw))
        {
            return new Dictionary<string, JsonElement>
            {
                ["type"] = JsonSerializer.SerializeToElement("object"),
            };
        }
        var parsed = JsonSerializer.Deserialize<Dictionary<string, JsonElement>>(raw);
        if (parsed == null)
        {
            throw new ArgumentException("input schema must be a JSON object");
        }
        if (!parsed.ContainsKey("type"))
        {
            parsed["type"] = JsonSerializer.SerializeToElement("object");
        }
        return parsed;
    }

    private static Dictionary<string, JsonElement> JsonElementToMutable(JsonElement element)
    {
        var mutable = new Dictionary<string, JsonElement>();
        foreach (var property in element.EnumerateObject())
        {
            mutable[property.Name] = property.Value.Clone();
        }
        return mutable;
    }
}
