/**
 * @name proxy config
 * @see proxies do not take effect in production, so there is no production config here
 * -------------------------------
 * The agent cannot take effect in the production environment
 * so there is no configuration of the production environment
 * For details, please see
 * https://pro.ant.design/docs/deploy
 *
 * @doc https://umijs.org/docs/guides/proxy
 */
export default {
  // Local dev proxy to the Server backend API
  dev: {
    '/api/': {
      target: process.env.CROUPIER_SERVER_BASE_URL || 'http://localhost:18780',
      changeOrigin: true,
    },
    // Under the file storage driver, uploads are served statically by the Server at /uploads/* (avatars use this).
    // In production frontend and backend share one origin, no proxy needed; in dev the frontend is on 8000 and the
    // Server on 18780, so without this proxy avatar requests 404 (docs/BUGS.md BUG-012).
    '/uploads/': {
      target: process.env.CROUPIER_SERVER_BASE_URL || 'http://localhost:18780',
      changeOrigin: true,
    },
  },

  /**
   * @name detailed proxy config
   * @doc https://github.com/chimurai/http-proxy-middleware
   */
  test: {
    // localhost:8000/api/** -> https://preview.pro.ant.design/api/**
    '/api/': {
      target: 'https://proapi.azurewebsites.net',
      changeOrigin: true,
      pathRewrite: { '^': '' },
    },
  },
  pre: {
    '/api/': {
      target: 'your pre url',
      changeOrigin: true,
      pathRewrite: { '^': '' },
    },
  },
};
