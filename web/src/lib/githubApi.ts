export const REPO_OWNER = 'wujun4code';
export const REPO_NAME = 'cage-os-factory';
export const REPO_SLUG = `${REPO_OWNER}/${REPO_NAME}`;

export interface ReleaseAsset {
  name: string;
  size: number;
  browser_download_url: string;
  updated_at: string;
}

export interface GitHubRelease {
  id: number;
  tag_name: string;
  name: string;
  body: string;
  html_url: string;
  published_at: string;
  assets: ReleaseAsset[];
}

export interface WorkflowRun {
  id: number;
  status: string;
  conclusion: string | null;
  html_url: string;
  created_at: string;
  updated_at: string;
  display_title?: string;
}

export function buildReleaseTag(os: string, arch: string, format: string): string {
  return `${os}-${arch}-${format}-latest`;
}

export function extractSha256FromReleaseBody(body: string): string | null {
  const m = body.match(/SHA256[^`]*`([a-f0-9]{64})`/i);
  return m ? m[1] : null;
}

export async function fetchReleases(): Promise<GitHubRelease[]> {
  const resp = await fetch(`https://api.github.com/repos/${REPO_SLUG}/releases?per_page=30`, {
    headers: { Accept: 'application/vnd.github+json' },
  });
  if (!resp.ok) {
    throw new Error(`GitHub Releases API returned HTTP ${resp.status}`);
  }
  return (await resp.json()) as GitHubRelease[];
}

export async function triggerDynamicImageBuild(params: {
  pat: string;
  os: string;
  arch: string;
  format: string;
  tools: string[];
  forceRebuild?: boolean;
}): Promise<void> {
  const resp = await fetch(
    `https://api.github.com/repos/${REPO_SLUG}/actions/workflows/build-image.yml/dispatches`,
    {
      method: 'POST',
      headers: {
        Accept: 'application/vnd.github+json',
        Authorization: `Bearer ${params.pat.trim()}`,
        'Content-Type': 'application/json',
      },
      body: JSON.stringify({
        ref: 'main',
        inputs: {
          os: params.os,
          arch: params.arch,
          format: params.format,
          tools: params.tools.join(','),
          force_rebuild: Boolean(params.forceRebuild),
        },
      }),
    },
  );
  if (!resp.ok) {
    const text = await resp.text().catch(() => '');
    throw new Error(`触发编译失败 (HTTP ${resp.status}): ${text || '请确认 PAT 具备 actions:write / repo 权限'}`);
  }
}

export async function fetchLatestBuildRuns(pat?: string): Promise<WorkflowRun[]> {
  const headers: Record<string, string> = { Accept: 'application/vnd.github+json' };
  if (pat && pat.trim()) {
    headers.Authorization = `Bearer ${pat.trim()}`;
  }
  const resp = await fetch(
    `https://api.github.com/repos/${REPO_SLUG}/actions/workflows/build-image.yml/runs?per_page=5`,
    { headers },
  );
  if (!resp.ok) {
    throw new Error(`查询 Actions 状态失败 (HTTP ${resp.status})`);
  }
  const json = (await resp.json()) as { workflow_runs?: WorkflowRun[] };
  return json.workflow_runs || [];
}

export function formatBytes(bytes: number): string {
  if (!bytes || bytes <= 0) return '0 B';
  const units = ['B', 'KB', 'MB', 'GB'];
  let val = bytes;
  let idx = 0;
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024;
    idx++;
  }
  return `${val.toFixed(idx >= 2 ? 1 : 0)} ${units[idx]}`;
}
