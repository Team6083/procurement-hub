// Generates src/api/generated (React Query hooks, request functions and models) from ../api/openapi.yaml.
// Run through `npm run gen:api` (also on npm install, dev and build); the output is not committed.
export default {
  hub: {
    input: '../api/openapi.yaml',
    output: {
      target: './src/api/generated/endpoints.ts',
      schemas: './src/api/generated/model',
      client: 'react-query',
      httpClient: 'fetch',
      mode: 'split',
      headers: true,
      clean: true,
      override: {
        query: { version: 5 },
        // Every request goes through the app's API client (token, renewal, ApiError).
        mutator: { path: './src/api/mutator.ts', name: 'apiFetch' },
        fetch: { includeHttpResponseReturnType: false },
      },
    },
  },
};
