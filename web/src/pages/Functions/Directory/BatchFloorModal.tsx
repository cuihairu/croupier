import React, { useEffect, useState } from 'react';
import { Alert, Modal, Typography } from 'antd';
import { useIntl } from '@umijs/max';
import VersionFloorSelect from './VersionFloorSelect';

const { Text } = Typography;

type BatchFloorModalProps = {
  open: boolean;
  /** Number of checked functions (the modal copy and confirm semantics depend on it) */
  count: number;
  submitting: boolean;
  /** #26: the union of all historical versions in scope (the floor only allows versions that have appeared historically) */
  versionOptions: string[];
  onSubmit: (minVersion: string) => void;
  onClose: () => void;
};

// The bulk version-floor modal: one unified value semantic -- pick one minVersion to apply to all
// checked functions (#26: switched to the server's history-version dropdown, no free input). An empty value cannot be submitted
// (bulk clearing uses a separate button + Popconfirm, not inside the modal).
// A separate file so the component can be tested in isolation (the whole-page index.tsx render chain is too heavy).
export default function BatchFloorModal({
  open,
  count,
  submitting,
  versionOptions,
  onSubmit,
  onClose,
}: BatchFloorModalProps) {
  const intl = useIntl();
  const [versionInput, setVersionInput] = useState('');

  // Reset the selection on every open (a leftover value from last time could cause a mistaken submit)
  useEffect(() => {
    if (open) setVersionInput('');
  }, [open]);

  const handleOk = () => {
    const minVersion = versionInput.trim();
    if (!minVersion || submitting) return;
    onSubmit(minVersion);
  };

  return (
    <Modal
      title={intl.formatMessage({
        id: 'pages.functionsDirectory.batch.modalTitle',
        defaultMessage: '批量设置版本门槛',
      })}
      open={open}
      onOk={handleOk}
      onCancel={onClose}
      confirmLoading={submitting}
      okButtonProps={{ disabled: !versionInput.trim() }}
      destroyOnHidden
    >
      <Alert
        type="info"
        showIcon
        title={intl.formatMessage(
          {
            id: 'pages.functionsDirectory.batch.modalDescription',
            defaultMessage: '将把已选 {count} 个函数的最低可注册函数版本统一设为所选值。',
          },
          { count },
        )}
        style={{ marginBottom: 16 }}
      />
      <Text strong>
        {intl.formatMessage({
          id: 'pages.functionsDirectory.batch.versionLabel',
          defaultMessage: '最低函数版本',
        })}
      </Text>
      <div style={{ marginTop: 8 }}>
        <VersionFloorSelect
          value={versionInput}
          options={versionOptions}
          submitting={submitting}
          allowClear={false}
          placeholder={intl.formatMessage({
            id: 'pages.functionsDirectory.batch.versionPlaceholder',
            defaultMessage: '选择历史版本',
          })}
          style={{ minWidth: 200, width: '100%' }}
          onChange={(next) => setVersionInput(next ?? '')}
        />
      </div>
    </Modal>
  );
}
