import { describe, expect, it, vi } from 'vitest'
import { defaultsPatch, keyPatch, providerPatch, testKey } from './settings'

const post = vi.fn()
vi.mock('./client', () => ({ default: { post: (...a: any[]) => post(...a), get: vi.fn(), put: vi.fn() } }))

describe('keyPatch', () => {
  it('saves one key, trimmed, and nothing else', () => {
    expect(keyPatch('embedding', ' sk-e ')).toEqual({ embedding: { api_key: 'sk-e' } })
    expect(keyPatch('brave', ' b ')).toEqual({ search: { brave: { api_key: 'b' } } })
    expect(keyPatch('openai', ' sk-a ')).toEqual({ providers: { openai: { api_key: 'sk-a' } } })
  })

  it('sends an empty key to remove it', () => {
    expect(keyPatch('serpapi', '')).toEqual({ search: { serpapi: { api_key: '' } } })
    expect(keyPatch('embedding', '   ')).toEqual({ embedding: { api_key: '' } })
  })
})

describe('defaultsPatch', () => {
  it('clears the model for auto and trims it otherwise', () => {
    expect(defaultsPatch('auto', 'gpt')).toEqual({ default_provider: 'auto', default_model: '' })
    expect(defaultsPatch('openai', ' gpt ')).toEqual({ default_provider: 'openai', default_model: 'gpt' })
  })
})

describe('providerPatch', () => {
  it('sends model and base URL without touching the key', () => {
    const p = providerPatch('ollama', { model: ' llama3 ', base_url: ' ' })
    expect(p).toEqual({ providers: { ollama: { model: 'llama3', base_url: '' } } })
    expect('api_key' in p.providers!.ollama).toBe(false)
  })
})

describe('testKey', () => {
  it('posts the typed key, or none', async () => {
    post.mockResolvedValue({ data: { ok: true } })
    await testKey('tavily', 'abc')
    expect(post).toHaveBeenLastCalledWith('/settings/test', { target: 'tavily', api_key: 'abc' })
    await testKey('embedding')
    expect(post).toHaveBeenLastCalledWith('/settings/test', { target: 'embedding' })
  })
})
