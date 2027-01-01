<template>
  <div class="flex items-start gap-2.5 rounded-xl border border-primary-100 bg-primary-50/50 px-4 py-3 text-xs leading-relaxed text-gray-600">
    <svg class="mt-0.5 h-4 w-4 shrink-0 text-primary-600" fill="none" viewBox="0 0 24 24" stroke="currentColor">
      <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.8" d="M7 7a2 2 0 11-4 0 2 2 0 014 0zm14-1a2 2 0 11-4 0 2 2 0 014 0zm-7 12a2 2 0 11-4 0 2 2 0 014 0zM7 7l10-1M6 9l5 7m6.5-8.3L13 16" />
    </svg>
    <p>
      <strong class="font-semibold text-gray-800">Looking for people, companies and how they connect?</strong>
      Knowledge bases are for documents you read and chat with. For resumes and anything with relationships, use
      <router-link to="/graph" class="font-semibold text-primary-700 hover:underline">Graph</router-link>.
    </p>
  </div>
</template>
