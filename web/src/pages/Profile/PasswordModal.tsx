import { useCallback } from 'react';
import { App, Alert, Form, Input } from 'antd';
import { ModalForm } from '@ant-design/pro-components';
import { useIntl } from '@umijs/max';
import { changeMyPassword } from '@/services/api/me';
import type { PasswordValues } from './shared';

/** The change-password modal (form/submit/reset self-contained; open is controlled). */
export default function PasswordModal({ open, onClose }: { open: boolean; onClose: () => void }) {
  const { message } = App.useApp();
  const intl = useIntl();
  // defaultMessage matches the zh-CN locale value: a readable fallback when a key is missing (the same pattern
  // as formatMessage on the other pages); the test-environment intl mock depends on defaultMessage too.
  const formatMessage = useCallback(
    (id: string, defaultMessage: string) => intl.formatMessage({ id, defaultMessage }),
    [intl],
  );

  return (
    <ModalForm<PasswordValues>
      open={open}
      onOpenChange={(v) => {
        if (!v) onClose();
      }}
      title={formatMessage('profile.password.modal.title', '修改密码')}
      modalProps={{ destroyOnHidden: true }}
      width={520}
      submitter={{
        searchConfig: { submitText: formatMessage('profile.password.modal.submit', '确认修改') },
      }}
      // under destroyOnHidden every open creates a fresh form instance, equivalent to the original resetFields on open
      onFinish={async (values) => {
        try {
          await changeMyPassword({
            current: values.current,
            password: values.password,
          });
          message.success(formatMessage('profile.password.success', '密码更新成功'));
          return true;
        } catch {
          // The original implementation toasted locally then rethrew; here a failure keeps the modal open per ModalForm semantics
          message.error(formatMessage('profile.password.error', '更新密码失败'));
          return false;
        }
      }}
    >
      <Alert
        title={formatMessage('profile.password.modal.warning', '继续之前请确保记住新密码。')}
        type="warning"
        showIcon
        style={{ marginBottom: 16 }}
      />
      <Form.Item
        name="current"
        label={formatMessage('profile.password.current', '当前密码')}
        rules={[{ required: true }]}
      >
        <Input.Password
          placeholder={formatMessage('profile.password.current.placeholder', '请输入当前密码')}
        />
      </Form.Item>
      <Form.Item
        name="password"
        label={formatMessage('profile.password.new', '新密码')}
        rules={[
          { required: true },
          { min: 6, message: formatMessage('profile.password.min.length', '至少 6 位字符') },
        ]}
      >
        <Input.Password
          placeholder={formatMessage('profile.password.new.placeholder', '请输入新密码')}
        />
      </Form.Item>
      <Form.Item
        name="confirm"
        label={formatMessage('profile.password.confirm', '确认密码')}
        rules={[
          { required: true },
          ({ getFieldValue }) => ({
            validator(_, value) {
              if (!value || getFieldValue('password') === value) {
                return Promise.resolve();
              }
              return Promise.reject(
                new Error(formatMessage('profile.password.mismatch', '两次输入的密码不一致')),
              );
            },
          }),
        ]}
      >
        <Input.Password
          placeholder={formatMessage('profile.password.confirm.placeholder', '再次输入新密码')}
        />
      </Form.Item>
    </ModalForm>
  );
}
