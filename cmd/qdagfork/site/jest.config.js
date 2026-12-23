// This Jest configuration file exports an object with various properties to configure Jest for TypeScript and Node.js environment testing.
export default {
  // Compile TypeScript with @swc/jest, using the same .swcrc as webpack. It does not type check: `npm run typecheck` does.
  transform: {
    '^.+\\.tsx?$': '@swc/jest',
  },
  // Run ES modules as they are: react-router has no other form. `npm test` turns on Node's support for it.
  extensionsToTreatAsEsm: ['.ts', '.tsx'],
  // Use the Node.js test environment for running tests in a Node.js environment.
  testEnvironment: 'node',
  // Define the root directory for tests.
  roots: ['<rootDir>/src'],
  // Define the test match pattern for Jest to find test files.
  testMatch: ['**/*.test.(ts|tsx)'],
  // Define the file extensions that Jest will recognize.
  moduleFileExtensions: ['ts', 'tsx', 'js', 'jsx', 'json', 'node'],
};
