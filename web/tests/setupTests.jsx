const localStorageMock = {
  getItem: jest.fn(),
  setItem: jest.fn(),
  removeItem: jest.fn(),
  clear: jest.fn(),
};

// cases with the @jest-environment node pragma (say stores/scope.node.test.ts) have no window,
// so all DOM-related setup is guarded; jsdom behavior is unchanged
if (typeof window !== 'undefined') {
  Object.defineProperty(window, 'localStorage', {
    value: localStorageMock,
    writable: true,
  });
}
global.localStorage = localStorageMock;

Object.defineProperty(URL, 'createObjectURL', {
  writable: true,
  value: jest.fn(),
});

class Worker {
  constructor(stringUrl) {
    this.url = stringUrl;
    this.onmessage = () => {};
  }

  postMessage(msg) {
    this.onmessage(msg);
  }
}
if (typeof window !== 'undefined') {
  window.Worker = Worker;
}

if (!global.ResizeObserver) {
  global.ResizeObserver = class ResizeObserver {
    observe() {}

    unobserve() {}

    disconnect() {}
  };
}

if (!global.MessageChannel) {
  global.MessageChannel = class MessageChannel {
    constructor() {
      const port = {
        onmessage: null,
        start() {},
        close() {},
        postMessage: (data) => {
          queueMicrotask(() => port.onmessage?.({ data }));
        },
      };
      this.port1 = port;
      this.port2 = port;
    }
  };
}

if (typeof window !== 'undefined') {
  const getComputedStyle = window.getComputedStyle;
  window.getComputedStyle = (element, pseudoElement) =>
    pseudoElement ? getComputedStyle(element) : getComputedStyle(element);
}

if (typeof window !== 'undefined') {
  // ref: https://github.com/ant-design/ant-design/issues/18774
  // a plain function instead of jest.fn: jest.resetAllMocks() wipes jest.fn implementations,
  // and a matchMedia returning undefined crashes antd's responsiveObserver outright (Row/Col).
  // matches stays false to keep the existing snapshot semantics (all breakpoints missed -> horizontal Steps, no gutter),
  // antd6 prefers addEventListener/removeEventListener (guarded by isFunction).
  if (!window.matchMedia) {
    Object.defineProperty(global.window, 'matchMedia', {
      writable: true,
      configurable: true,
      value: (query) => ({
        matches: false,
        media: query,
        onchange: null,
        addListener: () => {},
        removeListener: () => {},
        addEventListener: () => {},
        removeEventListener: () => {},
        dispatchEvent: () => false,
      }),
    });
  }
}
if (typeof window !== 'undefined') {
  const errorLog = console.error;
  Object.defineProperty(global.window.console, 'error', {
    writable: true,
    configurable: true,
    value: (...rest) => {
      const logStr = rest.join('');
      // since React 19.2 the template string became the interpolated component name (An update to X inside a test
      // was not wrapped in act); swallow both formats
      if (logStr.includes('inside a test was not wrapped in act(...)')) {
        return;
      }
      if (logStr.includes('ReactDOMTestUtils.act')) {
        return;
      }
      errorLog(...rest);
    },
  });
}

jest.mock(
  '@umijs/max',
  () => {
    const React = require('react');
    const request = jest.fn(async (url) => {
      if (typeof url === 'string' && url.includes('/api/v1/auth/login')) {
        return { token: 'test-token', user: { username: 'admin', roles: ['admin'] } };
      }
      if (typeof url === 'string' && url.includes('/api/v1/profile')) {
        return { username: 'admin', roles: ['admin'] };
      }
      return {};
    });
    const setInitialState = jest.fn((updater) => {
      if (typeof updater === 'function') {
        return updater({
          fetchUserInfo: async () => ({ name: 'admin', roles: ['admin'] }),
        });
      }
      return updater;
    });
    global.__UMI_SET_INITIAL_STATE__ = setInitialState;

    // formatMessage returns defaultMessage and does {placeholder} interpolation (real intl behavior;
    // same precedent as Support/Tickets Detail.test.tsx) -- ICU template strings like the PageStudio compiler warnings
    // have their interpolation fragments (keys/variable names/paths) asserted by tests; without interpolation they would be lost
    const formatMessage = (descriptor, values) =>
      Object.entries(values || {}).reduce(
        (msg, [key, val]) => msg.split(`{${key}}`).join(String(val)),
        descriptor.defaultMessage,
      );

    return {
      __esModule: true,
      history: {
        push: jest.fn(),
        replace: jest.fn(),
        location: { pathname: '/user/login' },
      },
      request,
      useIntl: () => ({ formatMessage }),
      // the composite-page editor (CompositeEditor) reads back ?pageKey=; tests default to no param
      useSearchParams: () => [new URLSearchParams(), jest.fn()],
      // the same implementation as useIntl: non-component contexts (module-level code like requestErrorConfig/bugs/pageSchema)
      // get intl via getIntl(); under tests it likewise returns defaultMessage
      getIntl: () => ({ formatMessage }),
      FormattedMessage: ({ defaultMessage }) =>
        React.createElement(React.Fragment, null, defaultMessage),
      SelectLang: () => null,
      Helmet: ({ children }) => React.createElement(React.Fragment, null, children),
      useModel: () => ({
        initialState: {
          fetchUserInfo: async () => ({ name: 'admin', roles: ['admin'] }),
        },
        setInitialState,
      }),
    };
  },
  { virtual: true },
);
