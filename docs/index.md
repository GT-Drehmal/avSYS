---
layout: home
title: avSYS
titleTemplate: A Minecraft server panel for Kubernetes
editLink: false

hero:
  name: avSYS
  text: A Minecraft server panel for Kubernetes
  tagline: For communities running many Minecraft servers on their own machines. Servers sleep when empty, every world is snapshotted, and it runs on k3s or any Kubernetes.
  image:
    light: /mark-light.svg
    dark: /mark-dark.svg
    alt: avSYS
  actions:
    - theme: brand
      text: User guide
      link: /user-guide
    - theme: alt
      text: Install
      link: /install
    - theme: alt
      text: GitHub
      link: https://github.com/GT-Drehmal/avSYS
---

<script setup>
import modpack from "./images/modpack.png";
import players from "./images/players.png";
import servers from "./images/servers.png";
import backups from "./images/backups.png";
import files from "./images/files.png";
import signIn from "./images/sign-in.png";
import groups from "./images/servers-groups.png";
import worlds from "./images/server-worlds.png";
import terminal from "./images/terminal-console.png";

const features = [
  {
    title: "Servers from anything",
    details: "One form for every way in: any version and loader, a modpack, a template, a copy, a snapshot, or a server you ran elsewhere. Mods and plugins from Modrinth or CurseForge, and ones already there are recognised.",
    image: modpack,
    link: "/user-guide#making-a-server",
  },
  {
    title: "Players, Java and Bedrock",
    details: "Members are whitelisted by role. Saved player lists go on any number of servers.",
    image: players,
    link: "/user-guide#players",
  },
  {
    title: "Sleeps when empty",
    details: "One address for every server. A server nobody is on goes to sleep and wakes when someone joins.",
    image: servers,
    link: "/user-guide#sleeping-and-waking",
  },
  {
    title: "Snapshots and offsite backups",
    details: "Every server is saved daily, and any time with one click, while it runs. Put one back, make a server or a template from it, or copy them offsite.",
    image: backups,
    link: "/user-guide#backups-and-snapshots",
  },
  {
    title: "Files, terminal and SFTP",
    details: "A file editor and a terminal in the browser. Or ssh, scp, sftp and VS Code with your own keys.",
    image: files,
    link: "/user-guide#ssh-sftp-and-vs-code",
  },
  {
    title: "Groups and archiving",
    details: "Sort servers, worlds and templates into groups. Put away last season's event without deleting it.",
    image: groups,
    link: "/user-guide#groups",
  },
  {
    title: "Every world on a server",
    details: "See each world in a server's folder, Multiverse maps included. Make one the main world, save it to the library, or swap it.",
    image: worlds,
    link: "/user-guide#servers-with-several-worlds",
  },
  {
    title: "The console in a terminal",
    details: "mc console, in the browser or over SSH: the live log, who is on, and commands completed as you type.",
    image: terminal,
    link: "/user-guide#console-files-and-terminal",
  },
  {
    title: "Organizations and sign-in",
    details: "Organizations with roles from viewer to owner. Sign in with a password, GitHub, Discord, Google, or your own sign-in, with two-factor by role. People join by invite link.",
    image: signIn,
    link: "/user-guide#signing-in",
  },
];
</script>

<Features :items="features" />
