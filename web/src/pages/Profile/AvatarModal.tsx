import { useCallback, useRef, useState } from 'react';
import { App, Form, Input, Upload } from 'antd';
import type { FormInstance } from 'antd';
import { ModalForm } from '@ant-design/pro-components';
import { InboxOutlined } from '@ant-design/icons';
import { useIntl } from '@umijs/max';
import { updateMyProfile } from '@/services/api/me';
import { buildAvatarObjectKey, uploadAsset } from '@/services/api/storage';
import UserAvatar from '@/components/UserAvatar';
import type { UploadProps } from 'antd/es/upload/interface';

type AvatarFormValues = { avatar: string };

/** The avatar modal: drag-upload (auto-persisted) or a manually filled URL; backfills the current avatar on open. */
export default function AvatarModal({
  open,
  avatar,
  displayName,
  username,
  onClose,
  onPersisted,
}: {
  open: boolean;
  avatar?: string;
  /** The display name feeding the avatar's initial-letter placeholder */
  displayName?: string;
  /** The login name feeding the avatar's initial-letter placeholder */
  username?: string;
  onClose: () => void;
  onPersisted: () => Promise<void>;
}) {
  const { message } = App.useApp();
  const intl = useIntl();
  const formatMessage = useCallback((id: string) => intl.formatMessage({ id }), [intl]);
  // After a successful upload the URL must be imperatively written back into the avatar field; formRef points at the currently
  // mounted form instance (under destroyOnHidden every open is a new instance, so it never holds a stale store)
  const formRef = useRef<FormInstance<AvatarFormValues> | undefined>(undefined);
  const [uploading, setUploading] = useState(false);

  const persistAvatar = async (avatarUrl: string, closeModal = true) => {
    await updateMyProfile({ avatar: avatarUrl });
    message.success(formatMessage('profile.avatar.success'));
    if (closeModal) {
      onClose();
    }
    await onPersisted();
  };

  const handleUpload: UploadProps['customRequest'] = async (options) => {
    const { file, onSuccess, onError } = options;

    setUploading(true);
    try {
      const uploaded = await uploadAsset(file as File, {
        path: buildAvatarObjectKey(file as File),
      });
      const avatarUrl = uploaded?.URL || '';
      if (!avatarUrl) {
        throw new Error('missing avatar url');
      }
      formRef.current?.setFieldsValue({ avatar: avatarUrl });
      await persistAvatar(avatarUrl);
      onSuccess?.(uploaded);
    } catch (error) {
      message.error(formatMessage('profile.update.error'));
      onError?.(error instanceof Error ? error : new Error(String(error)));
    } finally {
      setUploading(false);
    }
  };

  return (
    <ModalForm<AvatarFormValues>
      open={open}
      onOpenChange={(v) => {
        if (!v) onClose();
      }}
      formRef={formRef}
      title={formatMessage('profile.avatar.modal.title')}
      modalProps={{ destroyOnHidden: true }}
      width={520}
      submitter={{
        searchConfig: { submitText: formatMessage('profile.avatar.modal.submit') },
        // Aligned with the original confirmLoading={uploading}: the submit button loads only during upload
        // (the original implementation had no button loading during form submission; keep that consistent here)
        submitButtonProps: { loading: uploading },
      }}
      // Prefill the current avatar synchronously on open, replacing the original useEffect setFieldsValue
      initialValues={{ avatar: avatar || '' }}
      onFinish={async (values) => {
        try {
          await persistAvatar(values.avatar);
          return true;
        } catch {
          message.error(formatMessage('profile.update.error'));
          return false;
        }
      }}
    >
      <Form.Item noStyle dependencies={['avatar']}>
        {({ getFieldValue }) => {
          const avatarValue = getFieldValue('avatar') || avatar;
          return (
            <div className="avatar-upload-preview">
              {/* Shares the same component with the profile hero: src / placeholder use the same normalized result */}
              <UserAvatar size={72} src={avatarValue} name={displayName} username={username} />
              <div>
                <div className="avatar-upload-preview__title">
                  {formatMessage('profile.avatar.modal.title')}
                </div>
                <div className="avatar-upload-preview__hint">
                  {formatMessage('profile.avatar.modal.uploadHint')}
                </div>
              </div>
            </div>
          );
        }}
      </Form.Item>
      <Form.Item label={formatMessage('profile.avatar.modal.uploadLabel')}>
        <Upload.Dragger
          accept="image/*"
          maxCount={1}
          showUploadList={false}
          customRequest={handleUpload}
          disabled={uploading}
        >
          <p className="ant-upload-drag-icon">
            <InboxOutlined />
          </p>
          <p className="ant-upload-text">{formatMessage('profile.avatar.modal.dragText')}</p>
          <p className="ant-upload-hint">{formatMessage('profile.avatar.modal.dragHint')}</p>
        </Upload.Dragger>
      </Form.Item>
      <Form.Item
        name="avatar"
        label={formatMessage('profile.avatar.modal.label')}
        rules={[
          { required: true, message: formatMessage('profile.avatar.modal.required') },
          {
            validator(_, value) {
              if (!value) {
                return Promise.reject(new Error(formatMessage('profile.avatar.modal.required')));
              }
              try {
                new URL(value);
                return Promise.resolve();
              } catch {
                return Promise.reject(new Error(formatMessage('profile.avatar.modal.invalid')));
              }
            },
          },
        ]}
      >
        <Input placeholder={formatMessage('profile.avatar.modal.placeholder')} />
      </Form.Item>
    </ModalForm>
  );
}
