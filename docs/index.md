---
layout: home
title: hyprmoncfg
markdown_styles: false
seo:
  title: Arrange Hyprland monitors and switch profiles | hyprmoncfg
  full_title: true
  share_title: "hyprmoncfg: multi-monitor layouts for Hyprland"
  share_description: Arrange your monitors once. hyprmoncfg brings the layout back when they plug in or your lid closes.
  image:
    path: /assets/images/social-card.png
    alt: "hyprmoncfg: multi-monitor layouts for Hyprland. The layout editor with sample monitors."
    width: 1200
    height: 630
description: Arrange Hyprland monitors on a canvas, save each setup as a profile, and switch it automatically on hotplug and lid close. TUI and Omarchy panel.
permalink: /
hero:
  name: "hyprmoncfg:"
  text: multi&#8209;monitor layouts for&nbsp;Hyprland.
  tagline: >-
    <span data-hm-only="panel">Open hyprmoncfg from the Omarchy bar, drag your monitors into place and save the setup as a profile. It comes back whenever those monitors plug in or your laptop lid closes.</span><span data-hm-only="tui">Drag your monitors into place once and save the setup as a profile. hyprmoncfg brings it back whenever those monitors plug in or your laptop lid closes.</span>
  # One line per view: the Omarchy panel first, the TUI second. The home
  # page shows the chosen one and Copy copies only that.
  install:
    - command: omarchy plugin add https://github.com/crmne/omarchy-hyprmoncfg.git --enable
      label: Copy the install command
    - curl -fsSL https://hyprmoncfg.dev/install | sh
---

{::nomarkdown}
{% include hyprmoncfg/home.html %}
{:/nomarkdown}
