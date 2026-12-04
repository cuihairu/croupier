import { useCallback, useEffect } from 'react';
import { Button, Card, Col, Descriptions, Form, Input, Row, Space } from 'antd';
import {
  EditOutlined,
  HistoryOutlined,
  MailOutlined,
  PhoneOutlined,
  RocketOutlined,
  UserOutlined,
} from '@ant-design/icons';
import { useIntl } from '@umijs/max';
import type { FormInstance } from 'antd';
import { formatDateTime } from '@/utils/format';
import type { ProfileData } from './shared';

/** The basic-profile tab: Descriptions in view mode / the form in edit mode (the form instance is held by the host page --
 * the hero edit button and cancel refill share it). */
export default function InfoTab({
  profile,
  editing,
  form,
  loading,
  latestLoginIP,
  onEdit,
  onCancelEdit,
  onSubmit,
}: {
  profile: ProfileData;
  editing: boolean;
  form: FormInstance;
  loading: boolean;
  latestLoginIP: string;
  onEdit: () => void;
  onCancelEdit: () => void;
  onSubmit: (values: ProfileData) => void;
}) {
  const intl = useIntl();
  const formatMessage = useCallback((id: string) => intl.formatMessage({ id }), [intl]);
  const notSet = formatMessage('profile.info.notSet');

  // Refills the form once the profile data lands.
  //
  // Deliberately placed here rather than in the data layer: <Form> exists only after InfoTab mounts, and InfoTab lives inside
  // the Tabs "profile" panel with antd lazy rendering. If the data layer (which runs under every tab) called
  // setFieldsValue, the instance would be unconnected while the user stays on another tab and antd would warn every time
  // (the antd warning that a useForm instance is not connected to a Form element; docs/BUGS.md BUG-008).
  //
  // The deps take only three fields: values the user typed during editing must not be overwritten by a background refresh.
  const { displayName, email, phone } = profile || {};
  useEffect(() => {
    form.setFieldsValue({
      displayName: displayName || profile?.nickname,
      email,
      phone,
    });
  }, [form, displayName, email, phone, profile?.nickname]);

  const infoItems = [
    {
      title: formatMessage('profile.info.user.id'),
      value: profile?.id ?? notSet,
      icon: <UserOutlined />,
    },
    {
      title: formatMessage('profile.info.username'),
      value: profile?.username ?? notSet,
      icon: <UserOutlined />,
    },
    {
      title: formatMessage('profile.info.email'),
      value: profile?.email ?? notSet,
      icon: <MailOutlined />,
    },
    {
      title: formatMessage('profile.info.phone'),
      value: profile?.phone || notSet,
      icon: <PhoneOutlined />,
    },
    {
      title: formatMessage('profile.info.joined'),
      value: profile?.createdAt ? formatDateTime(String(profile.createdAt)) : notSet,
      icon: <RocketOutlined />,
    },
    {
      title: formatMessage('profile.info.last.login'),
      value: profile?.lastLoginAt ? formatDateTime(String(profile.lastLoginAt)) : notSet,
      icon: <HistoryOutlined />,
    },
    {
      title: formatMessage('profile.info.last.login.ip'),
      value: latestLoginIP,
      icon: <HistoryOutlined />,
    },
  ];

  return (
    <Row gutter={[24, 24]}>
      <Col xs={24}>
        <Card
          title={
            editing
              ? formatMessage('profile.section.profileForm')
              : formatMessage('profile.account.info')
          }
          extra={
            editing ? (
              <Space>
                <Button onClick={onCancelEdit}>{formatMessage('profile.edit.cancel')}</Button>
                <Button type="primary" loading={loading} onClick={() => form.submit()}>
                  {formatMessage('profile.save')}
                </Button>
              </Space>
            ) : (
              <Button type="primary" icon={<EditOutlined />} onClick={onEdit}>
                {formatMessage('profile.hero.edit')}
              </Button>
            )
          }
        >
          {!editing ? (
            <Descriptions column={1} size="middle">
              {infoItems.map((item) => (
                <Descriptions.Item key={item.title} label={item.title}>
                  <Space>
                    {item.icon}
                    <span>{item.value || formatMessage('profile.info.notSet')}</span>
                  </Space>
                </Descriptions.Item>
              ))}
            </Descriptions>
          ) : null}
          {/*
            The form stays mounted and is merely hidden outside edit mode: the `form` instance is created by the parent's useForm
            and reused (setFieldsValue refill before entering edit, submit on save). If <Form> rendered only in edit mode,
            the instance would sit "unconnected" while not editing and antd would warn on every render:
            (the antd warning that a useForm instance is not connected to a Form element).
            hidden keeps it mounted (display:none keeps it out of layout), visually identical to before.
          */}
          <div hidden={!editing}>
            <Form form={form} layout="vertical" onFinish={onSubmit}>
              <Form.Item
                name="displayName"
                label={formatMessage('profile.info.display.name')}
                rules={[
                  {
                    required: true,
                    message: formatMessage('profile.display.name.required'),
                  },
                  {
                    max: 50,
                    message: formatMessage('profile.display.name.max.length'),
                  },
                ]}
              >
                <Input placeholder={formatMessage('profile.display.name.placeholder')} />
              </Form.Item>

              <Form.Item
                name="email"
                label={formatMessage('profile.info.email')}
                rules={[{ type: 'email', message: formatMessage('profile.email.invalid') }]}
              >
                <Input placeholder={formatMessage('profile.email.placeholder')} />
              </Form.Item>

              <Form.Item
                name="phone"
                label={formatMessage('profile.info.phone')}
                rules={[
                  { max: 20, message: formatMessage('profile.phone.max.length') },
                  {
                    pattern: /^1[3-9]\d{9}$/,
                    message: formatMessage('profile.phone.invalid'),
                  },
                ]}
              >
                <Input placeholder={formatMessage('profile.phone.placeholder')} />
              </Form.Item>
            </Form>
          </div>
        </Card>
      </Col>
    </Row>
  );
}
