export default async () => {
  const { defineConfig } = await import("vitest/config");
  const path = await import("path");
  const { default: vue } = await import("@vitejs/plugin-vue");
  const { default: Icons } = await import("unplugin-icons/vite");

  return defineConfig({
    plugins: [vue(), Icons({ compiler: "vue3" })],
    test: {
      globalSetup: "./test/setup.ts",
      include: ["**/*.test.ts"],
    },
    resolve: {
      alias: {
        "@": path.resolve(__dirname, ".."),
        "~~": path.resolve(__dirname, ".."),
        "~": path.resolve(__dirname, ".."),
      },
    },
  });
};
