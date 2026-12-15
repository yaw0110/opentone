<!-- OpenTone mark: open aperture + a single tone curve. currentColor for themes. -->
<template>
  <svg class="brand-mark" viewBox="0 0 32 32" aria-hidden="true" fill="none">
    <!-- Open ring: sound aperture, gap on the lower right -->
    <path
      class="brand-mark-ring"
      d="M24.8 22.6A11 11 0 1 1 26 16"
      stroke="currentColor"
      stroke-width="1.7"
      stroke-linecap="round"
    />
    <!-- Tone: a rising waveform that settles into a note head -->
    <path
      class="brand-mark-tone"
      d="M9.5 18.2c1.6-3.8 3.2-6.4 5.2-6.4 1.7 0 2.4 1.8 3.4 4.6.7 2 1.5 3.6 2.8 3.6 1.8 0 2.7-2.2 3.6-4.8"
      stroke="currentColor"
      stroke-width="1.55"
      stroke-linecap="round"
      stroke-linejoin="round"
    />
    <circle class="brand-mark-node" cx="24.5" cy="14.2" r="1.55" fill="currentColor" />
  </svg>
</template>
