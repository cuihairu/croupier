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

namespace Croupier.Sdk.Models;

/// <summary>
/// The function descriptor
/// </summary>
public class FunctionDescriptor
{
    /// <summary>
    /// The function's unique identifier
    /// </summary>
    public string Id { get; set; } = string.Empty;

    /// <summary>
    /// The function version
    /// </summary>
    public string Version { get; set; } = "1.0.0";

    /// <summary>
    /// The business resource or capability-domain identifier
    /// </summary>
    public string? Resource { get; set; }

    /// <summary>
    /// The business action identifier
    /// </summary>
    public string? Operation { get; set; }

    /// <summary>
    /// The capability type (collection_query, item_query, create, update, delete, action, task, report)
    /// </summary>
    public string? Capability { get; set; }

    /// <summary>
    /// The execution mode (sync, task). Approval uses a separate ApprovalPolicy, not an execution enum value.
    /// </summary>
    public string? Execution { get; set; }

    /// <summary>
    /// Whether approval must complete before execution.
    /// </summary>
    public bool ApprovalRequired { get; set; }

    /// <summary>
    /// The optional approval-flow identifier.
    /// </summary>
    public string? ApprovalPolicyKey { get; set; }

    /// <summary>
    /// The risk level (safe, warning, high, danger)
    /// </summary>
    public string? Risk { get; set; } = "warning";

    /// <summary>
    /// The permission identifier
    /// </summary>
    public string? Permission { get; set; }

    /// <summary>
    /// Whether it is enabled
    /// </summary>
    public bool Enabled { get; set; } = true;

    /// <summary>
    /// A short summary, for the function catalog and search
    /// </summary>
    public string? Summary { get; set; }

    /// <summary>
    /// The function description
    /// </summary>
    public string? Description { get; set; }

    /// <summary>
    /// The stable operation ID; the function ID works as the default
    /// </summary>
    public string? OperationId { get; set; }

    /// <summary>
    /// Whether it is deprecated
    /// </summary>
    public bool Deprecated { get; set; }

    /// <summary>
    /// The input-parameter JSON Schema
    /// </summary>
    public string? InputSchema { get; set; }

    /// <summary>
    /// The output-result JSON Schema
    /// </summary>
    public string? OutputSchema { get; set; }

    /// <summary>
    /// The tag list (aligned with the other SDKs' string[])
    /// </summary>
    public List<string>? Tags { get; set; }

    /// <summary>
    /// Validates whether the descriptor is valid
    /// </summary>
    public bool IsValid()
    {
        if (string.IsNullOrWhiteSpace(Id))
            return false;

        if (string.IsNullOrWhiteSpace(Version))
            return false;

        return true;
    }
}
