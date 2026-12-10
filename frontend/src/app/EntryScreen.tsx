import { useEffect, useId, useRef, useState } from 'react'
import DifficultyPicker from './DifficultyPicker'
import { registrationMessage, telegramRegistrationMessage } from './flow'
import { normalizeDisplayName, normalizeRoomCode } from '../registration/input'
import { register } from '../registration/registration'
import type {
  RegistrationInput,
  RegistrationOutcome,
} from '../registration/registration'
import {
  difficulties,
  ErrAlreadyInRoom,
  TypeTelegramCreatePracticeRoom,
  TypeTelegramCreateRoom,
  TypeTelegramJoinRoom,
} from '../protocol/types'
import type { Difficulty } from '../protocol/types'
import {
  telegramRegister,
  type TelegramActionInput,
  type TelegramConflictContext,
  type TelegramRegistrationOutcome,
} from '../registration/telegram'
import type { StoredSession } from '../session/session'
import type { TelegramAdapter } from '../telegram/adapter'

interface EntryScreenProps {
  initialRoomCode: string
  invalidInvite?: boolean
  initialAlert?: string | null
  telegram?: TelegramAdapter
  onRegistered: (session: StoredSession) => void
  onConflict?: (
    conflict: TelegramConflictContext,
    pendingAction: TelegramActionInput,
  ) => void
  onPendingChange?: (pending: boolean) => void
}

interface FieldErrors {
  name?: string
  code?: string
}

export default function EntryScreen({
  initialRoomCode,
  invalidInvite = false,
  initialAlert = null,
  telegram,
  onRegistered,
  onConflict,
  onPendingChange,
}: EntryScreenProps) {
  const isTelegram = telegram?.isTelegram() ?? false
  const [name, setName] = useState('')
  const [code, setCode] = useState(initialRoomCode)
  const [difficulty, setDifficulty] = useState<Difficulty>(difficulties[0])
  const [pending, setPending] = useState(false)
  const [fieldErrors, setFieldErrors] = useState<FieldErrors>({})
  const [alertText, setAlertText] = useState<string | null>(
    initialAlert ??
      (invalidInvite
        ? 'That invite link is invalid. Check the link, or enter a room code below.'
        : null),
  )
  const inFlight = useRef(false)
  const mounted = useRef(true)
  const pendingRef = useRef(onPendingChange)
  pendingRef.current = onPendingChange
  useEffect(() => {
    mounted.current = true
    return () => {
      mounted.current = false
      pendingRef.current?.(false)
    }
  }, [])
  const nameErrorId = useId()
  const codeErrorId = useId()

  async function submit(
    action: 'create_room' | 'join_room' | 'create_practice_room',
  ) {
    if (inFlight.current) {
      return
    }
    const roomCode = normalizeRoomCode(code)
    const errors: FieldErrors = {}
    if (action === 'join_room' && roomCode === '') {
      errors.code = 'Enter the room code.'
    }

    if (isTelegram) {
      setFieldErrors(errors)
      setAlertText(null)
      if (errors.code !== undefined) {
        return
      }
      const initData = telegram?.getInitData() ?? ''
      const input: TelegramActionInput =
        action === 'create_room'
          ? { type: TypeTelegramCreateRoom }
          : action === 'create_practice_room'
            ? { type: TypeTelegramCreatePracticeRoom, difficulty }
            : { type: TypeTelegramJoinRoom, room_code: roomCode }
      inFlight.current = true
      pendingRef.current?.(true)
      setPending(true)
      let outcome: TelegramRegistrationOutcome
      try {
        outcome = await telegramRegister(initData, input)
      } catch {
        outcome = { ok: false, error: 'internal_error' }
      } finally {
        inFlight.current = false
        if (mounted.current) {
          pendingRef.current?.(false)
          setPending(false)
        }
      }
      if (!mounted.current) return
      if (outcome.ok) {
        onRegistered(outcome.session)
        return
      }
      if (outcome.error === ErrAlreadyInRoom) {
        if (onConflict) {
          onConflict(outcome.conflict, input)
        } else {
          setAlertText(registrationMessage(outcome.error, roomCode).text)
        }
        return
      }
      setAlertText(telegramRegistrationMessage(outcome.error, roomCode))
      return
    }

    const displayName = normalizeDisplayName(name)
    if (displayName === null) {
      errors.name = registrationMessage('invalid_message', null).text
    }
    setFieldErrors(errors)
    setAlertText(null)
    if (displayName === null || errors.code !== undefined) {
      return
    }

    const input: RegistrationInput =
      action === 'create_room'
        ? { type: 'create_room', display_name: displayName }
        : action === 'create_practice_room'
          ? { type: action, display_name: displayName, difficulty }
          : {
              type: 'join_room',
              room_code: roomCode,
              display_name: displayName,
            }
    inFlight.current = true
    pendingRef.current?.(true)
    setPending(true)
    let outcome: RegistrationOutcome
    try {
      outcome = await register(input)
    } catch {
      outcome = { ok: false, error: 'internal_error' }
    } finally {
      inFlight.current = false
      if (mounted.current) {
        pendingRef.current?.(false)
        setPending(false)
      }
    }
    if (!mounted.current) return
    if (outcome.ok) {
      onRegistered(outcome.session)
      return
    }
    const message = registrationMessage(outcome.error, roomCode)
    if (message.field === 'display_name') {
      setFieldErrors({ name: message.text })
    } else {
      setAlertText(message.text)
    }
  }

  return (
    <form className="panel" noValidate>
      <fieldset className="form-fields">
        <legend>Create or join a room</legend>
        {!isTelegram && (
          <>
            <label className="field">
              Display name
              <input
                type="text"
                value={name}
                autoComplete="nickname"
                disabled={pending}
                aria-invalid={fieldErrors.name !== undefined}
                aria-describedby={
                  fieldErrors.name !== undefined ? nameErrorId : undefined
                }
                onChange={(event) => setName(event.target.value)}
              />
            </label>
            {fieldErrors.name !== undefined && (
              <p id={nameErrorId} className="field-error" role="alert">
                {fieldErrors.name}
              </p>
            )}
          </>
        )}
        <label className="field">
          Room code (to join)
          <input
            type="text"
            value={code}
            autoCapitalize="characters"
            autoComplete="off"
            disabled={pending}
            spellCheck={false}
            aria-invalid={fieldErrors.code !== undefined}
            aria-describedby={
              fieldErrors.code !== undefined ? codeErrorId : undefined
            }
            onChange={(event) => setCode(event.target.value)}
          />
        </label>
        {fieldErrors.code !== undefined && (
          <p id={codeErrorId} className="field-error" role="alert">
            {fieldErrors.code}
          </p>
        )}
        <div className="actions">
          <button
            type="button"
            disabled={pending}
            onClick={() => void submit('create_room')}
          >
            Create room
          </button>
          <button
            type="button"
            disabled={pending}
            onClick={() => void submit('join_room')}
          >
            Join room
          </button>
        </div>
        <fieldset className="practice">
          <legend>Practice</legend>
          <DifficultyPicker
            value={difficulty}
            onChange={setDifficulty}
            disabled={pending}
          />
          <div className="actions">
            <button
              type="button"
              disabled={pending}
              onClick={() => void submit('create_practice_room')}
            >
              Play vs bots
            </button>
          </div>
        </fieldset>
      </fieldset>
      {pending && <p className="note">Working…</p>}
      {alertText !== null && (
        <p className="form-error" role="alert">
          {alertText}
        </p>
      )}
    </form>
  )
}
