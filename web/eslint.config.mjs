// ESLint flat config: code-quality gate for the frontend.
// Design-token rules live in scripts/check-design.mjs (DESIGN.md);
// this config only catches code problems tsc does not.
import js from "@eslint/js";
import globals from "globals";
import reactHooks from "eslint-plugin-react-hooks";
import tseslint from "typescript-eslint";

export default tseslint.config(
  { ignores: ["dist", "node_modules"] },
  js.configs.recommended,
  ...tseslint.configs.recommended,
  {
    files: ["src/**/*.{ts,tsx}"],
    languageOptions: {
      ecmaVersion: 2022,
      globals: globals.browser,
    },
    plugins: { "react-hooks": reactHooks },
    rules: {
      ...reactHooks.configs.recommended.rules,
      "@typescript-eslint/no-unused-vars": [
        "error",
        { argsIgnorePattern: "^_", varsIgnorePattern: "^_" },
      ],
      // No any, anywhere (tests included): postJson used to default
      // to Record<string, any>, so every response field read was
      // unchecked. Name the response type (or OkResponse) instead.
      "@typescript-eslint/no-explicit-any": "error",
      // Non-null assertion is the same lie in miniature; narrow
      // with a real check (instanceof / !== undefined) instead.
      "@typescript-eslint/no-non-null-assertion": "error",
      // Object-literal assertions ({...} as TaskInfo) fake a full
      // object from a partial one; annotate the variable instead.
      "@typescript-eslint/consistent-type-assertions": [
        "error",
        { assertionStyle: "as", objectLiteralTypeAssertions: "never" },
      ],
      "no-restricted-syntax": [
        "error",
        {
          // Double assertion (x as unknown as T) bypasses the
          // compiler entirely. The only sanctioned assertions are
          // the single boundary casts in lib/api.ts, where unknown
          // JSON becomes the caller's named T.
          selector: "TSAsExpression[expression.type='TSAsExpression']",
          message:
            "双重断言（as unknown as）禁止：用 unknown 收窄（isRecord/instanceof/类型守卫），或在 lib/api.ts 边界命名响应类型。",
        },
        {
          // catch binds unknown; (e as Error).message lies when a
          // non-Error is thrown. errorText() narrows once.
          selector:
            "TSAsExpression[typeAnnotation.typeName.name='Error']",
          message:
            "禁止 (e as Error) 强转：catch 到的是 unknown，用 lib/api 的 errorText(e) 收窄。",
        },
        {
          // TS infers T = unknown when the generic is omitted, so
          // tsc alone cannot make it mandatory. Every API call must
          // name its response shape at the call site.
          selector:
            "CallExpression[callee.name=/^(postJson|getJson|cachedJson)$/]:not([typeArguments])",
          message:
            "postJson/getJson/cachedJson 必须写明响应类型泛型（只关心成功用 OkResponse，预取用 unknown）。",
        },
      ],
    },
  },
);
