import { defineStore } from 'pinia'
import { ref } from 'vue'
import * as docsApi from '../api/documents'
import type { KnowledgeBase, Document, ResumeProfile } from '../types'

export const useDocumentStore = defineStore('documents', () => {
  const knowledgeBases = ref<KnowledgeBase[]>([])
  const selectedKB = ref<KnowledgeBase | null>(null)
  const documents = ref<Document[]>([])
  const totalDocs = ref(0)
  const loading = ref(false)
  const profiles = ref<ResumeProfile[]>([])

  async function fetchKnowledgeBases() {
    try {
      const { data } = await docsApi.listKnowledgeBases()
      knowledgeBases.value = data || []
    } catch (err) {
      console.error('Failed to fetch knowledge bases:', err)
      knowledgeBases.value = []
    }
  }

  async function createKnowledgeBase(name: string, description: string, type: string = 'general') {
    const { data } = await docsApi.createKnowledgeBase(name, description, type)
    knowledgeBases.value.unshift(data)
    return data
  }

  async function deleteKnowledgeBase(id: string) {
    await docsApi.deleteKnowledgeBase(id)
    knowledgeBases.value = knowledgeBases.value.filter((kb) => kb.id !== id)
    if (selectedKB.value?.id === id) {
      selectedKB.value = null
    }
  }

  function selectKB(kb: KnowledgeBase) {
    selectedKB.value = kb
    fetchDocuments(kb.id)
    if (kb.type === 'resume') {
      fetchProfiles(kb.id)
    } else {
      profiles.value = []
    }
  }

  async function fetchProfiles(kbId: string) {
    try {
      const { data } = await docsApi.listProfiles(kbId)
      profiles.value = data || []
    } catch (err) {
      console.error('Failed to fetch profiles:', err)
      profiles.value = []
    }
  }

  async function fetchDocuments(kbId: string, page = 1) {
    loading.value = true
    try {
      const { data } = await docsApi.listDocuments(kbId, page)
      documents.value = data.documents || []
      totalDocs.value = data.total
    } finally {
      loading.value = false
    }
  }

  async function uploadDocument(kbId: string, file: File) {
    const { data } = await docsApi.uploadDocument(kbId, file)
    documents.value.unshift(data)
    return data
  }

  async function removeDocument(id: string) {
    await docsApi.deleteDocument(id)
    documents.value = documents.value.filter((d) => d.id !== id)
  }

  async function refreshDocuments() {
    if (selectedKB.value) {
      await fetchDocuments(selectedKB.value.id)
    }
  }

  return {
    knowledgeBases,
    selectedKB,
    documents,
    totalDocs,
    loading,
    profiles,
    fetchKnowledgeBases,
    createKnowledgeBase,
    deleteKnowledgeBase,
    selectKB,
    fetchDocuments,
    uploadDocument,
    removeDocument,
    refreshDocuments,
    fetchProfiles,
  }
})
