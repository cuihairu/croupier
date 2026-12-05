import { Request, Response } from 'express';

const waitTime = (time: number = 100) => {
  return new Promise((resolve) => {
    setTimeout(() => {
      resolve(true);
    }, time);
  });
};

async function getFakeCaptcha(req: Request, res: Response) {
  await waitTime(2000);
  return res.json('captcha-xxx');
}

const { ANT_DESIGN_PRO_ONLY_DO_NOT_USE_IN_YOUR_PRODUCTION } = process.env;

/**
 * Current user's access; empty means not logged in.
 * current user access, if is '', user need login
 * In pro preview mode access is granted by default.
 */
let access = ANT_DESIGN_PRO_ONLY_DO_NOT_USE_IN_YOUR_PRODUCTION === 'site' ? 'admin' : '';

const getAccess = () => {
  return access;
};

// The code accepts both the local service mock and static data from the deployed site
export default {
  // Values may be Object or Array
  'GET /api/currentUser': (req: Request, res: Response) => {
    if (!getAccess()) {
      res.status(401).send({
        data: {
          isLogin: false,
        },
        errorCode: '401',
        errorMessage: '请先登录！',
        success: true,
      });
      return;
    }
    res.send({
      success: true,
      data: {
        name: 'Serati Ma',
        avatar: 'https://gw.alipayobjects.com/zos/antfincdn/XAosXuNZyF/BiazfanxmamNRoxxVxka.png',
        userid: '00000001',
        email: 'antdesign@alipay.com',
        signature: '海纳百川，有容乃大',
        title: '交互专家',
        group: '蚂蚁金服－某某某事业群－某某平台部－某某技术部－UED',
        tags: [
          {
            key: '0',
            label: '很有想法的',
          },
          {
            key: '1',
            label: '专注设计',
          },
          {
            key: '2',
            label: '辣~',
          },
          {
            key: '3',
            label: '大长腿',
          },
          {
            key: '4',
            label: '川妹子',
          },
          {
            key: '5',
            label: '海纳百川',
          },
        ],
        notifyCount: 12,
        unreadCount: 11,
        country: 'China',
        access: getAccess(),
        geographic: {
          province: {
            label: '浙江省',
            key: '330000',
          },
          city: {
            label: '杭州市',
            key: '330100',
          },
        },
        address: '西湖区工专路 77 号',
        phone: '0752-268888888',
      },
    });
  },
  // GET POST may be omitted
  'GET /api/users': [
    {
      key: '1',
      name: 'John Brown',
      age: 32,
      address: 'New York No. 1 Lake Park',
    },
    {
      key: '2',
      name: 'Jim Green',
      age: 42,
      address: 'London No. 1 Lake Park',
    },
    {
      key: '3',
      name: 'Joe Black',
      age: 32,
      address: 'Sidney No. 1 Lake Park',
    },
  ],
  'POST /api/login/account': async (req: Request, res: Response) => {
    const { password, username, type } = req.body;
    await waitTime(2000);
    if (password === 'ant.design' && username === 'admin') {
      res.send({
        status: 'ok',
        type,
        currentAuthority: 'admin',
      });
      access = 'admin';
      return;
    }
    // F: MFA scenario (mfa-admin) -> without totpCode returns 401 + mfa_required;
    // totpCode=123456 logs in, other codes are treated as wrong codes
    if (username === 'mfa-admin' && password === 'ant.design') {
      const { totpCode } = req.body;
      if (!totpCode) {
        access = 'guest';
        res.status(401).send({
          error: 'mfa_required',
          message: '该账号已启用两步验证，请输入动态验证码',
        });
        return;
      }
      if (totpCode === '123456') {
        res.send({
          token: 'mock-jwt-token-mfa',
          user: {
            username: 'mfa-admin',
            nickname: 'MFA 管理员',
            roles: ['admin'],
          },
        });
        access = 'admin';
        return;
      }
      access = 'guest';
      res.status(401).send({
        error: 'invalid_totp_code',
        message: '动态验证码错误',
      });
      return;
    }
    if (password === 'ant.design' && username === 'user') {
      res.send({
        status: 'ok',
        type,
        currentAuthority: 'user',
      });
      access = 'user';
      return;
    }
    if (type === 'mobile') {
      res.send({
        status: 'ok',
        type,
        currentAuthority: 'admin',
      });
      access = 'admin';
      return;
    }

    res.send({
      status: 'error',
      type,
      currentAuthority: 'guest',
    });
    access = 'guest';
  },
  // Login method config (public): the login page renders the credential form / SSO entries from it. Without this mock,
  // the static E2E server's SPA fallback would return index.html; providers was once misread as a string,
  // "disabling" credential login and wiping the username field on the mock E2E login page.
  'GET /api/v1/auth/providers': (req: Request, res: Response) => {
    res.json({
      local: true,
      ldap: false,
      oidc: false,
      github: false,
      wechat: false,
      genericoauth: false,
      register: false,
    });
  },
  // Mock for /api/v1/auth/login endpoint used by the app
  'POST /api/v1/auth/login': async (req: Request, res: Response) => {
    const { password, username } = req.body;
    await waitTime(1000);
    const validAdmin =
      username === 'admin' && (password === 'ant.design' || password === 'admin123');
    if (validAdmin) {
      res.send({
        token: 'mock-jwt-token-admin',
        user: {
          username: 'admin',
          nickname: '管理员',
          roles: ['admin'],
        },
      });
      access = 'admin';
      return;
    }
    // F: MFA scenario (mfa-admin) -> without totpCode returns 401 + mfa_required;
    // totpCode=123456 logs in, other codes are treated as wrong codes
    if (username === 'mfa-admin' && password === 'ant.design') {
      const { totpCode } = req.body;
      if (!totpCode) {
        access = 'guest';
        res.status(401).send({
          error: 'mfa_required',
          message: '该账号已启用两步验证，请输入动态验证码',
        });
        return;
      }
      if (totpCode === '123456') {
        res.send({
          token: 'mock-jwt-token-mfa',
          user: {
            username: 'mfa-admin',
            nickname: 'MFA 管理员',
            roles: ['admin'],
          },
        });
        access = 'admin';
        return;
      }
      access = 'guest';
      res.status(401).send({
        error: 'invalid_totp_code',
        message: '动态验证码错误',
      });
      return;
    }
    if (password === 'ant.design' && username === 'user') {
      res.send({
        token: 'mock-jwt-token-user',
        user: {
          username: 'user',
          nickname: '普通用户',
          roles: ['user'],
        },
      });
      access = 'user';
      return;
    }
    res.status(401).send({
      error: 'unauthorized',
      message: '用户名或密码错误',
    });
  },
  'POST /api/login/outLogin': (req: Request, res: Response) => {
    access = '';
    res.send({ data: {}, success: true });
  },
  'POST /api/register': (req: Request, res: Response) => {
    res.send({ status: 'ok', currentAuthority: 'user', success: true });
  },
  'GET /api/500': (req: Request, res: Response) => {
    res.status(500).send({
      timestamp: 1513932555104,
      status: 500,
      error: 'error',
      message: 'error',
      path: '/base/category/list',
    });
  },
  'GET /api/404': (req: Request, res: Response) => {
    res.status(404).send({
      timestamp: 1513932643431,
      status: 404,
      error: 'Not Found',
      message: 'No message available',
      path: '/base/category/list/2121212',
    });
  },
  'GET /api/403': (req: Request, res: Response) => {
    res.status(403).send({
      timestamp: 1513932555104,
      status: 403,
      error: 'Forbidden',
      message: 'Forbidden',
      path: '/base/category/list',
    });
  },
  'GET /api/401': (req: Request, res: Response) => {
    res.status(401).send({
      timestamp: 1513932555104,
      status: 401,
      error: 'Unauthorized',
      message: 'Unauthorized',
      path: '/base/category/list',
    });
  },

  // Mock profile endpoints
  'GET /api/v1/profile': (req: Request, res: Response) => {
    if (!getAccess()) {
      res.status(401).send({ error: 'unauthorized', message: '未授权' });
      return;
    }
    res.send({
      id: 1,
      username: 'admin',
      nickname: '管理员',
      displayName: '管理员',
      email: 'admin@example.com',
      active: true,
      roles: ['admin'],
      createdAt: '2024-01-01T00:00:00Z',
      updatedAt: '2024-01-01T00:00:00Z',
    });
  },

  // Mock games endpoint
  'GET /api/v1/profile/games': (req: Request, res: Response) => {
    if (!getAccess()) {
      res.status(401).send({ error: 'unauthorized', message: '未授权' });
      return;
    }
    res.send({
      games: [
        {
          gameId: 'test-game',
          gameName: '测试游戏',
          envs: ['development', 'staging', 'prod'],
        },
      ],
    });
  },

  // Scope switch (login state kept)
  'PATCH /api/v1/profile/scope': (req: Request, res: Response) => {
    if (!getAccess()) {
      res.status(401).send({ error: 'unauthorized', message: '未授权' });
      return;
    }
    res.send({ status: 'ok' });
  },

  // Mock permissions endpoint
  'GET /api/v1/profile/permissions': (req: Request, res: Response) => {
    if (!getAccess()) {
      res.status(401).send({ error: 'unauthorized', message: '未授权' });
      return;
    }
    res.send({
      permissions: [],
      admin: true,
      roles: ['admin'],
    });
  },

  'GET  /api/login/captcha': getFakeCaptcha,
};
