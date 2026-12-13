export const repository = "https://github.com/mak-alex/foliowake";
export const latestPage = repository + "/releases/latest";
const synologyPackage = "dsm7-v1000.spk";

export const packages = {
  windows: [
    ["x86-64", "windows-amd64.zip", "desktop"],
    ["ARM64", "windows-arm64.zip", "desktop"],
    ["x86", "windows-386.zip", "webCLI"],
  ],
  macos: [["Apple Silicon", "darwin-arm64.zip", "desktop"]],
  linux: [
    ["x86-64", "linux-amd64.zip", "desktop"],
    ["ARM64", "linux-arm64.zip", "desktop"],
    ["x86", "linux-386.zip", "webCLI"],
    ["ARMv7", "linux-armv7.zip", "webCLI"],
  ],
  android: [["APK", "android.apk", "apk"]],
  synology: [["v1000", synologyPackage, "spk"]],
};

function assetName(version, suffix) {
  if (suffix === "SHA256SUMS") return suffix;
  if (suffix !== synologyPackage) return `foliowake-${version}-${suffix}`;
  // Номер стабильной сборки DSM вычисляется как в scripts/synology_spk.py.
  if (!/^(?:0|[1-9]\d{0,2})(?:\.(?:0|[1-9]\d{0,2})){2}$/.test(version)) return "";
  const [major, minor, patch] = version.split(".").map(Number);
  const revision = 1_000_000 + major * 1_000_000 + minor * 1000 + patch;
  return revision <= 999_999_999 ? `foliowake-${version}-${revision}-${suffix}` : "";
}

export function releaseLinks(data) {
  const tag = data?.tag_name;
  if (typeof tag !== "string" || !/^v\d+\.\d+\.\d+$/.test(tag) || data.draft || data.prerelease) {
    return { page: latestPage, version: "", downloads: new Map() };
  }
  const page = repository + "/releases/tag/" + tag;
  const base = repository + "/releases/download/" + tag + "/";
  const downloads = new Map();
  const assets = Array.isArray(data.assets) ? data.assets : [];
  for (const suffix of [...Object.values(packages).flat().map((item) => item[1]), "SHA256SUMS"]) {
    const name = assetName(tag.slice(1), suffix);
    if (!name) continue;
    const url = base + name;
    if (assets.some((asset) => asset?.name === name && asset.browser_download_url === url && asset.state === "uploaded")) {
      downloads.set(suffix, url);
    }
  }
  return { page, version: tag, downloads };
}

export async function latestRelease() {
  const headers = { Accept: "application/vnd.github+json" };
  if (process.env.GH_TOKEN) headers.Authorization = "Bearer " + process.env.GH_TOKEN;
  try {
    const response = await fetch("https://api.github.com/repos/mak-alex/foliowake/releases/latest", {
      headers,
      signal: AbortSignal.timeout(8000),
    });
    if (!response.ok) throw new Error("HTTP " + response.status);
    return releaseLinks(await response.json());
  } catch (error) {
    console.warn("GitHub Releases: " + error.message + ". Используется ссылка на страницу выпуска.");
    return releaseLinks(null);
  }
}
