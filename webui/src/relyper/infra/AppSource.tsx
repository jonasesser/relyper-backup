// relyper #106: where an app comes from – the Git repository, branch and
// commit it is built from, or the images of its services with their
// registry digest. Shown on the app card and in the restore panel.
import React from "react";
import { Badge, Box, Flex, Link, Stack, Text } from "@chakra-ui/react";
import type { AppSource, GitSource, ImageSource } from "./infraApi";

// webURL turns a remote URL into the repository's web address, or "" when
// it has none (only http(s) and scp-like git@host:path addresses).
export const webURL = (url?: string) => {
  if (!url) return "";
  let u = url.trim();
  const scp = /^[A-Za-z0-9._-]+@([A-Za-z0-9.-]+):(?!\/)(.+)$/.exec(u);
  if (scp) u = `https://${scp[1]}/${scp[2]}`;
  if (!/^https?:\/\/[^/\s]+\/\S+$/.test(u)) return "";
  return u.replace(/\.git$/, "").replace(/\/$/, "");
};

// repoLabel is the remote without scheme and ".git".
export const repoLabel = (url?: string) =>
  (url || "")
    .replace(/^[a-z+]+:\/\//, "")
    .replace(/^git@/, "")
    .replace(/\.git$/, "");

const shortID = (id?: string) =>
  (id || "").replace(/^sha256:/, "").slice(0, 12);

const date = (s?: string) => {
  if (!s) return "";
  const d = new Date(s);
  return isNaN(d.getTime()) ? "" : d.toLocaleDateString();
};

const Dot = () => (
  <Text as="span" color="fg.subtle">
    ·
  </Text>
);

const GitRow = ({ g, showService }: { g: GitSource; showService: boolean }) => {
  const web = webURL(g.url);
  const commit = shortID(g.commit);
  return (
    <Flex gap={1.5} wrap="wrap" align="baseline" data-testid="source-git">
      <Badge colorPalette="green" variant="subtle" size="sm">
        Git
      </Badge>
      {showService && g.service && <Text fontWeight="medium">{g.service}</Text>}
      {g.url ? (
        web ? (
          <Link
            href={web}
            target="_blank"
            rel="noopener noreferrer"
            wordBreak="break-all"
            color="blue.fg"
          >
            {repoLabel(g.url)}
          </Link>
        ) : (
          <Text wordBreak="break-all">{repoLabel(g.url)}</Text>
        )
      ) : (
        <Text color="fg.muted">no remote</Text>
      )}
      {g.branch && (
        <>
          <Dot />
          <Text>{g.branch}</Text>
        </>
      )}
      {commit && (
        <>
          <Dot />
          {web ? (
            <Link
              href={`${web}/commit/${g.commit}`}
              target="_blank"
              rel="noopener noreferrer"
              fontFamily="mono"
              color="blue.fg"
              title={g.commit}
            >
              {commit.slice(0, 7)}
            </Link>
          ) : (
            <Text fontFamily="mono" title={g.commit}>
              {commit.slice(0, 7)}
            </Text>
          )}
        </>
      )}
      {g.commit_time && (
        <>
          <Dot />
          <Text color="fg.muted">{date(g.commit_time)}</Text>
        </>
      )}
      {g.subject && (
        <Text
          color="fg.muted"
          flexBasis={{ base: "100%", md: "auto" }}
          minW="0"
          truncate
          title={g.author ? `${g.subject} – ${g.author}` : g.subject}
        >
          {g.subject}
        </Text>
      )}
    </Flex>
  );
};

const ImageRow = ({
  im,
  showService,
}: {
  im: ImageSource;
  showService: boolean;
}) => (
  <Flex gap={1.5} wrap="wrap" align="baseline" data-testid="source-image">
    <Badge colorPalette={im.built ? "gray" : "blue"} variant="subtle" size="sm">
      {im.built ? "Built here" : "Image"}
    </Badge>
    {showService && <Text fontWeight="medium">{im.service}</Text>}
    <Text wordBreak="break-all">
      {im.name}
      {im.tag ? `:${im.tag}` : ""}
    </Text>
    {im.digest && (
      <>
        <Dot />
        <Text fontFamily="mono" color="fg.muted" title={im.digest}>
          {im.digest.replace(/^.*@/, "").slice(0, 19)}
        </Text>
      </>
    )}
    {!im.digest && !im.built && im.id && (
      <>
        <Dot />
        <Text fontFamily="mono" color="fg.muted" title={im.id}>
          ID {shortID(im.id)}
        </Text>
      </>
    )}
    {im.created && (
      <>
        <Dot />
        <Text color="fg.muted">built {date(im.created)}</Text>
      </>
    )}
  </Flex>
);

export const AppSourceView = ({ source }: { source?: AppSource }) => {
  if (!source) return null;
  const git = source.git || [];
  const images = source.images || [];
  const services = new Set([
    ...git.map((g) => g.service || ""),
    ...images.map((i) => i.service),
  ]);
  const showService = services.size > 1;
  return (
    <Box fontSize="xs" data-testid="app-source">
      <Text fontWeight="medium" fontSize="sm" mb={0.5}>
        Source
      </Text>
      <Stack gap={1}>
        {git.map((g) => (
          <GitRow key={g.path} g={g} showService={showService} />
        ))}
        {images.map((im) => (
          <ImageRow
            key={im.service + im.image}
            im={im}
            showService={showService}
          />
        ))}
      </Stack>
    </Box>
  );
};
