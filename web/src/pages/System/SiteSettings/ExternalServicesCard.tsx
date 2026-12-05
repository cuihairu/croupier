/**
 * The external services inventory card (ops tab, server-status-provider batch S3).
 *
 * Read-only display of the enabled state of the file-side platform-interface external services (GET /site/external-services;
 * the L2 config file is the source of truth, the L3 database override does not apply): the herald alert egress, alertInbound
 * alert inbound (alertmanager/generic), and the serverStatus maintenance-status source. Three states:
 * active = enabled with all required items present (the same criteria as the svc assembly check); configured = the config file
 * has the section but items are missing (the missing items name the config keys or env var names); not configured.
 *
 * Masking: only env var names and "set / not set" are shown; values are never echoed back (aligned with the notification
 * snapshot smtpPasswordSet criteria).
 *
 * Boundary (honest): page-side config editing belongs to the config-organization ticket (docs/design/
 * config-organization.md, pending user review); this card is not editable; changes require editing
 * server.yaml and a restart.
 */
import React, { useEffect, useRef, useState } from 'react';
import { Alert, Card, Space, Tag, Typography } from 'antd';
import { FormattedMessage, useIntl } from '@umijs/max';
import {
  fetchExternalServices,
  type ExternalServiceEntry,
  type ExternalServicesSnapshot,
} from '@/services/api/sites';
import { extractErrorMessage } from '@/utils/errors';

const { Text } = Typography;

/** Service name to display copy: dynamic provider names (serverStatus.<provider>) are matched by prefix */
function serviceLabel(
  format: (id: string, def: string, values?: Record<string, string>) => string,
  name: string,
): string {
  if (name === 'herald') {
    return format(
      'pages.systemSiteSettings.maintenance.externalServices.service.herald',
      '告警出口（herald）',
    );
  }
  if (name.startsWith('alertInbound.')) {
    return format(
      'pages.systemSiteSettings.maintenance.externalServices.service.alertInbound',
      '告警入站（{source}）',
      {
        source: name.slice('alertInbound.'.length),
      },
    );
  }
  if (name.startsWith('serverStatus.')) {
    return format(
      'pages.systemSiteSettings.maintenance.externalServices.service.serverStatus',
      '状态源（{provider}）',
      {
        provider: name.slice('serverStatus.'.length),
      },
    );
  }
  return name;
}

function stateTag(svc: ExternalServiceEntry): React.ReactNode {
  if (svc.active) {
    return (
      <Tag color="success" data-state="active">
        <FormattedMessage
          id="pages.systemSiteSettings.maintenance.externalServices.state.active"
          defaultMessage="已启用"
        />
      </Tag>
    );
  }
  if (svc.configured) {
    return (
      <Tag color="warning" data-state="inactive">
        <FormattedMessage
          id="pages.systemSiteSettings.maintenance.externalServices.state.inactive"
          defaultMessage="配置未生效"
        />
      </Tag>
    );
  }
  return (
    <Tag data-state="unconfigured">
      <FormattedMessage
        id="pages.systemSiteSettings.maintenance.externalServices.state.unconfigured"
        defaultMessage="未配置"
      />
    </Tag>
  );
}

export default function ExternalServicesCard() {
  const intl = useIntl();
  const [snapshot, setSnapshot] = useState<ExternalServicesSnapshot | null>(null);
  const [error, setError] = useState<string>('');
  const mountedRef = useRef(true);
  useEffect(() => {
    mountedRef.current = true;
    fetchExternalServices()
      .then((snap) => {
        if (mountedRef.current) setSnapshot(snap);
      })
      .catch((err: unknown) => {
        if (!mountedRef.current) return;
        setError(
          extractErrorMessage(
            err,
            intl.formatMessage({
              id: 'pages.systemSiteSettings.maintenance.externalServices.loadFailed',
              defaultMessage: '加载外部服务清单失败',
            }),
          ),
        );
      });
    return () => {
      mountedRef.current = false;
    };
  }, []);

  const format = (id: string, def: string, values?: Record<string, string>) =>
    intl.formatMessage({ id, defaultMessage: def }, values);

  return (
    <Card
      size="small"
      title={
        <FormattedMessage
          id="pages.systemSiteSettings.maintenance.externalServices.title"
          defaultMessage="外部服务（配置文件）"
        />
      }
    >
      <Space orientation="vertical" style={{ width: '100%' }} size="small">
        <Text type="secondary">
          <FormattedMessage
            id="pages.systemSiteSettings.maintenance.externalServices.subtitle"
            defaultMessage="只读呈现 server.yaml 配置的外部服务启用态；修改需编辑配置文件并重启。"
          />
        </Text>
        {error ? (
          <Alert
            type="error"
            showIcon
            title={
              <FormattedMessage
                id="pages.systemSiteSettings.maintenance.externalServices.loadFailed"
                defaultMessage="加载外部服务清单失败"
              />
            }
            description={error}
          />
        ) : null}
        {(snapshot?.services ?? []).map((svc) => (
          <div key={svc.name} data-service={svc.name}>
            <Space size="small" wrap>
              <Text strong>{serviceLabel(format, svc.name)}</Text>
              {stateTag(svc)}
              {svc.secretEnv ? (
                <Tag
                  color={svc.secretSet ? 'processing' : 'error'}
                  data-secret={svc.secretSet ? 'set' : 'unset'}
                >
                  {svc.secretEnv}:{' '}
                  {svc.secretSet ? (
                    <FormattedMessage
                      id="pages.systemSiteSettings.maintenance.externalServices.secretSet"
                      defaultMessage="已设置"
                    />
                  ) : (
                    <FormattedMessage
                      id="pages.systemSiteSettings.maintenance.externalServices.secretUnset"
                      defaultMessage="未设置"
                    />
                  )}
                </Tag>
              ) : null}
            </Space>
            {svc.missing && svc.missing.length > 0 ? (
              <div>
                <Text type="secondary">
                  <FormattedMessage
                    id="pages.systemSiteSettings.maintenance.externalServices.missing"
                    defaultMessage="缺项"
                  />
                  ：
                </Text>
                {svc.missing.map((m) => (
                  <Text key={m} code style={{ marginRight: 4 }}>
                    {m}
                  </Text>
                ))}
              </div>
            ) : null}
            {svc.detail ? (
              <div>
                <Text type="secondary" code>
                  {svc.detail}
                </Text>
              </div>
            ) : null}
          </div>
        ))}
      </Space>
    </Card>
  );
}
