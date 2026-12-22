import { AIReviews, AIStatusStrip } from '@/components/AIPanel'
import { PageTabs } from '@/components/PageTabs'
import { ModelLeaderboard } from '@/pages/AIModelsPage'

export function AIPage() {
  return (
    <div className="space-y-6">
      <AIStatusStrip />
      <PageTabs
        tabs={[
          { value: 'reviews', label: 'Reviews', content: <AIReviews /> },
          { value: 'models', label: 'Models', content: <ModelLeaderboard /> },
        ]}
      />
    </div>
  )
}
