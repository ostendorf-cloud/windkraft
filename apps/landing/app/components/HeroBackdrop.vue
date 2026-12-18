<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The background of the hero: a grid, a wash of the accent and a large rotor outline. The styles
// are in assets/css/landing.css. Nothing here is read by assistive technology.
</script>

<template>
  <div class="hero-backdrop" aria-hidden="true">
    <div class="hero-grid" />
    <div class="hero-rotor">
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" focusable="false">
        <circle cx="12" cy="12" r="11.4" stroke-width="0.03" />
        <circle cx="12" cy="12" r="8.2" stroke-width="0.03" />
        <circle cx="12" cy="12" r="4.6" stroke-width="0.03" />
        <g stroke-width="0.07" stroke-linejoin="round">
          <path d="M12 12 L10.6 0.6 Q12 -0.8 13.4 0.6 Z" />
          <path d="M12 12 L10.6 0.6 Q12 -0.8 13.4 0.6 Z" transform="rotate(120 12 12)" />
          <path d="M12 12 L10.6 0.6 Q12 -0.8 13.4 0.6 Z" transform="rotate(240 12 12)" />
        </g>
      </svg>
    </div>
  </div>
</template>
