import { useCallback, useState } from 'react';
import { App, Button, Input, Progress, Space, Upload } from 'antd';
import { UploadOutlined } from '@ant-design/icons';
import { FormattedMessage, useIntl } from '@umijs/max';
import { extractErrorMessage } from '@/utils/errors';
import GameIcon, { GAME_ICON_SIZE } from '@/components/GameIcon';
import { GAME_ICON_MAX_BYTES, uploadGameIcon } from '@/services/api/games';
import type { UploadProps } from 'antd/es/upload/interface';

/** The accept set for icon uploads; the backend sniffIconKind judges by content, this is only a pre-filter. */
export const GAME_ICON_ACCEPT = '.png,.jpg,.jpeg,.webp,.svg';

const GAME_ICON_ALLOWED_MIME = new Set(['image/png', 'image/jpeg', 'image/webp', 'image/svg+xml']);

/**
 * Client-side pre-validation of icon files: a type allowlist (MIME or the .svg extension) + a size cap.
 * Returns null on pass, otherwise copy that can go straight into message.error; the backend's magic-number
 * sniffing still has the final say -- this blocks obvious mistakes and saves a round trip.
 */
export function validateGameIconFile(
  file: File,
  formatMessage: (descriptor: { id: string; defaultMessage: string }) => string,
): string | null {
  const typeOk = GAME_ICON_ALLOWED_MIME.has(file.type) || /\.svg$/i.test(file.name);
  if (!typeOk) {
    return formatMessage({
      id: 'component.gameIconField.badType',
      defaultMessage: '仅支持 png/jpg/webp/svg 格式的图标',
    });
  }
  if (file.size > GAME_ICON_MAX_BYTES) {
    return formatMessage({
      id: 'component.gameIconField.oversize',
      defaultMessage: '图标文件超过 2MB 大小上限',
    });
  }
  return null;
}

/**
 * The game icon field (a controlled form component): manual URL entry and local file upload; a successful
 * upload automatically writes the accessible URL back into the form value, with the input's prefix
 * previewing it live via GameIcon.
 *
 * Used as the direct child of a Form.Item name="icon" (the value/onChange protocol), so the save chain
 * does not need to know the upload exists.
 */
export default function GameIconField({
  value,
  onChange,
  disabled,
}: {
  value?: string;
  onChange?: (value: string) => void;
  disabled?: boolean;
}) {
  const { message } = App.useApp();
  const intl = useIntl();
  const [uploading, setUploading] = useState(false);
  const [percent, setPercent] = useState(0);

  const formatMessage = useCallback(
    (descriptor: { id: string; defaultMessage: string }) => intl.formatMessage(descriptor),
    [intl],
  );

  const beforeUpload = useCallback(
    (file: File) => {
      const problem = validateGameIconFile(file, formatMessage);
      if (problem) {
        message.error(problem);
        return Upload.LIST_IGNORE;
      }
      return true;
    },
    [formatMessage, message],
  );

  const customRequest: UploadProps['customRequest'] = async ({ file, onSuccess, onError }) => {
    setUploading(true);
    setPercent(0);
    try {
      const result = await uploadGameIcon(file as File, setPercent);
      onChange?.(result.url);
      message.success(
        intl.formatMessage({
          id: 'component.gameIconField.uploaded',
          defaultMessage: '图标已上传并回填',
        }),
      );
      onSuccess?.(result);
    } catch (error) {
      // AUD-030: do not surface the raw exception message -- prefer the backend's unified error body message.
      message.error(
        extractErrorMessage(
          error,
          intl.formatMessage({ id: 'app.request.error.default', defaultMessage: '请求失败' }),
        ),
      );
      onError?.(error instanceof Error ? error : new Error(String(error)));
    } finally {
      setUploading(false);
    }
  };

  return (
    <Space orientation="vertical" style={{ width: '100%' }} size={8}>
      <Input
        value={value}
        onChange={(event) => onChange?.(event.target.value)}
        placeholder="https://..."
        allowClear
        disabled={disabled}
        data-testid="game-icon-input"
        prefix={<GameIcon icon={value} name={value || 'game'} size={GAME_ICON_SIZE.sm} />}
      />
      <Upload
        accept={GAME_ICON_ACCEPT}
        maxCount={1}
        showUploadList={false}
        beforeUpload={beforeUpload}
        customRequest={customRequest}
        disabled={disabled || uploading}
      >
        <Button
          icon={<UploadOutlined />}
          loading={uploading}
          disabled={disabled || uploading}
          data-testid="game-icon-upload"
        >
          <FormattedMessage id="component.gameIconField.upload" defaultMessage="上传图标" />
        </Button>
      </Upload>
      {uploading ? (
        <Progress percent={percent} size="small" data-testid="game-icon-progress" />
      ) : null}
    </Space>
  );
}
