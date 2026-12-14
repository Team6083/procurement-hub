import type { BatchStatus } from '../../api/types';

const ENDED: BatchStatus[] = ['completed', 'cancelled', 'proposal_rejected'];

/** A batch that is over: nothing more happens to it. The list hides these unless asked. */
export const isEndedBatch = (b: { status: BatchStatus }) => ENDED.includes(b.status);
