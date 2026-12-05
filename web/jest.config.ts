export default async () => {
  return {
    rootDir: '.',
    testEnvironment: 'jsdom',
    // The default babel-istanbul provider is broken (@babel/core 8 x minimatch 10
    // CJS interop: the instrument phase reports "minimatch is not a function");
    // pinned to the v8 provider (same statements/branches accounting)
    coverageProvider: 'v8',
    testMatch: ['**/?(*.)+(spec|test).[jt]s?(x)'],
    testPathIgnorePatterns: ['/node_modules/', '<rootDir>/e2e/', '<rootDir>/e2e-verify/'],
    // Non *.test.* files under __tests__ are test scaffolding (e.g. the Dashboard express mock
    // server helper); once imported by tests they enter the v8 provider denominator, so all are excluded
    coveragePathIgnorePatterns: ['/node_modules/', '/__tests__/[^/]+\\.(ts|tsx|js|jsx)$'],
    transform: {
      '^.+\\.(t|j)sx?$': [
        'ts-jest',
        {
          tsconfig: '<rootDir>/tsconfig.jest.json',
        },
      ],
    },
    transformIgnorePatterns: [
      '/node_modules/(?!(?:@rjsf|@x0k|@ant-design|antd|lodash-es|@faker-js)/|\\.pnpm/(?:@rjsf\\+|@x0k\\+|@ant-design\\+|antd@|lodash-es@|@faker-js\\+))',
    ],
    moduleNameMapper: {
      '^@/(.*)$': '<rootDir>/src/$1',
      '^@@/(.*)$': '<rootDir>/tests/umi/$1',
      '\\.(css|less|scss|sass)$': '<rootDir>/tests/umi/styleMock.js',
    },
    testEnvironmentOptions: {
      url: 'http://localhost:8000',
    },
    setupFiles: ['./tests/setupTests.jsx'],
    setupFilesAfterEnv: ['@testing-library/jest-dom'],
    globals: {
      localStorage: null,
    },
  };
};
