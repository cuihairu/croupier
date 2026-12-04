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

using Croupier.Sdk.Configuration;
using Croupier.Sdk.Models;
using Microsoft.Extensions.Configuration;
using Microsoft.Extensions.DependencyInjection;
using Microsoft.Extensions.Options;

namespace Croupier.Sdk.Extensions;

/// <summary>
/// Service-collection extensions
/// </summary>
public static class ServiceCollectionExtensions
{
    /// <summary>
    /// Adds the Croupier SDK to the service collection
    /// </summary>
    /// <param name="services">The service collection</param>
    /// <param name="configAction">The configuration action</param>
    /// <returns>The service collection (for chaining)</returns>
    /// <exception cref="ArgumentNullException">Thrown when services is null</exception>
    public static IServiceCollection AddCroupier(
        this IServiceCollection services,
        Action<ClientConfig>? configAction = null)
    {
        if (services == null)
        {
            throw new ArgumentNullException(nameof(services));
        }

        // Use Configure to support IOptionsSnapshot
        services.Configure<ClientConfig>(options =>
        {
            configAction?.Invoke(options);
        });

        // register the core services
        services.AddSingleton<CroupierClient>();

        return services;
    }

    /// <summary>
    /// Adds the Croupier SDK to the service collection (from a configuration section)
    /// </summary>
    /// <param name="services">The service collection</param>
    /// <param name="section">The configuration section</param>
    /// <returns>The service collection (for chaining)</returns>
    public static IServiceCollection AddCroupier(
        this IServiceCollection services,
        IConfigurationSection section)
    {
        services.Configure<ClientConfig>(section);
        services.AddSingleton<CroupierClient>();

        return services;
    }

    /// <summary>
    /// Adds the Croupier SDK with a configuration provider
    /// </summary>
    /// <param name="services">The service collection</param>
    /// <param name="configProvider">The configuration provider</param>
    /// <returns>The service collection (for chaining)</returns>
    /// <exception cref="ArgumentNullException">Thrown when services or configProvider is null</exception>
    public static IServiceCollection AddCroupier(
        this IServiceCollection services,
        ICroupierConfigProvider configProvider)
    {
        if (services == null)
        {
            throw new ArgumentNullException(nameof(services));
        }
        if (configProvider == null)
        {
            throw new ArgumentNullException(nameof(configProvider));
        }

        var config = configProvider.GetConfig();
        services.AddSingleton(Options.Create(config));
        services.AddSingleton<CroupierClient>();

        return services;
    }

    /// <summary>
    /// Registers an L3 invoker. Invokers use a separate <see cref="InvokerConfig"/> to reach the Server HTTP API,
    /// and do not reuse the Provider's <see cref="ClientConfig"/> or the Agent gateway.
    /// </summary>
    /// <param name="services">The service collection.</param>
    /// <param name="configAction">The invoker configuration action.</param>
    /// <returns>The service collection (for chaining).</returns>
    /// <exception cref="ArgumentNullException">Thrown when services is null.</exception>
    public static IServiceCollection AddCroupierInvoker(
        this IServiceCollection services,
        Action<InvokerConfig>? configAction = null)
    {
        ArgumentNullException.ThrowIfNull(services);
        var config = new InvokerConfig();
        configAction?.Invoke(config);
        services.AddSingleton(config);
        services.AddSingleton<CroupierInvoker>();
        return services;
    }
}
