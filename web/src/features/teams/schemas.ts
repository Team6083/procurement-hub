import { z } from 'zod';
import { SUPPORTED_LANGUAGES } from '../../i18n/detect';

export const SLUG_RE = /^[a-z0-9]+(-[a-z0-9]+)*$/;

// Messages are i18n keys, translated where the error is rendered.
export const createTeamSchema = z.object({
  slug: z
    .string()
    .trim()
    .min(1, 'common:validation.required')
    .max(63, 'common:validation.tooLong')
    .regex(SLUG_RE, 'teams:validation.slug'),
  name: z.string().trim().min(1, 'common:validation.required').max(200, 'common:validation.tooLong'),
  description: z.string(),
  firstAdminUserId: z.string().min(1, 'common:validation.required'),
});
export type CreateTeamForm = z.infer<typeof createTeamSchema>;

export const generalSchema = z.object({
  name: z.string().trim().min(1, 'common:validation.required').max(200, 'common:validation.tooLong'),
  description: z.string(),
  visibility: z.enum(['public', 'members']),
  locale: z.enum(SUPPORTED_LANGUAGES),
  priority: z.object({
    '1': z.string().max(200, 'common:validation.tooLong'),
    '2': z.string().max(200, 'common:validation.tooLong'),
    '3': z.string().max(200, 'common:validation.tooLong'),
    '4': z.string().max(200, 'common:validation.tooLong'),
    '5': z.string().max(200, 'common:validation.tooLong'),
  }),
  /** Ascending, as the server returns it. */
  enabledPriorities: z.array(z.number()).min(1, 'teams:validation.priorities'),
});
export type GeneralForm = z.infer<typeof generalSchema>;

export const roleMappingSchema = z.object({
  claim: z.enum(['groups', 'roles']),
  pattern: z.string().trim().min(1, 'common:validation.required'),
  team: z.string().trim().min(1, 'common:validation.required'),
  role: z.enum(['member', 'admin']),
  enabled: z.boolean(),
  description: z.string(),
  // No trim: the server rejects leading and trailing whitespace instead of cleaning it.
  subgroup: z.string().refine((v) => v === v.trim(), 'admin:subgroupSpaces'),
});
export type RoleMappingForm = z.infer<typeof roleMappingSchema>;
